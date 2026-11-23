// Command imagematch measures how accurately the catalog quality service's
// product image matching check (Qwen2.5-VL 3B through Ollama) tells whether
// a product image matches the product's name and description.
//
// It does not reimplement the check. For each labelled case it runs the
// service's own code path:
//
//  1. media.Inspector fetches the image and makes the same JPEG preview
//     (JUDGE_IMAGE_SIDE, default 448 px) the service hands to the model;
//  2. judge.Ollama.Judge sends it with the product's name and description,
//     using the service's prompt, schema and options, unchanged;
//  3. Verdict.ImageMatchesProduct is the prediction: true = MATCH,
//     false = MISMATCH.
//
// The prediction is compared with the case's manually labelled expected
// result. Nothing else judges the answers.
//
// Usage (from the repository root):
//
//	go run ./eval/imagematch
//	go run ./eval/imagematch -limit 10
//	go run ./eval/imagematch -resume        # continue a stopped run
//
// See eval/imagematch/README.md for the flags and how to read the results.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ion/winroom/catalog-quality/internal/judge"
	"github.com/ion/winroom/catalog-quality/internal/media"
)

type config struct {
	dataset      string
	out          string
	ollamaURL    string
	model        string
	market       string
	imageSide    int
	judgeTimeout time.Duration
	mediaTimeout time.Duration
	limit        int
	only         string
	positive     string
	warmup       bool
	resume       bool
	workers      int
}

func main() {
	cfg := config{}
	flag.StringVar(&cfg.dataset, "dataset", "eval/imagematch/dataset.csv", "labelled dataset CSV")
	flag.StringVar(&cfg.out, "out", "eval/imagematch/results.csv", "per-case CSV report to write")
	flag.StringVar(&cfg.ollamaURL, "ollama", envOr("OLLAMA_URL", "http://localhost:11434"), "Ollama server URL (env OLLAMA_URL)")
	flag.StringVar(&cfg.model, "model", envOr("JUDGE_MODEL", "qwen2.5vl:3b"), "model name (env JUDGE_MODEL)")
	flag.StringVar(&cfg.market, "market", envOr("JUDGE_MARKET", "Indonesia"), "market passed to the prompt (env JUDGE_MARKET)")
	flag.IntVar(&cfg.imageSide, "image-side", envInt("JUDGE_IMAGE_SIDE", 448), "longer side of the image sent to the model, px (env JUDGE_IMAGE_SIDE)")
	flag.DurationVar(&cfg.judgeTimeout, "judge-timeout", time.Duration(envInt("JUDGE_TIMEOUT_SECONDS", 180))*time.Second, "timeout for one model request (env JUDGE_TIMEOUT_SECONDS)")
	flag.DurationVar(&cfg.mediaTimeout, "media-timeout", time.Duration(envInt("MEDIA_TIMEOUT_SECONDS", 10))*time.Second, "timeout for fetching one image (env MEDIA_TIMEOUT_SECONDS)")
	flag.IntVar(&cfg.limit, "limit", 0, "run only the first N cases (0 = all)")
	flag.StringVar(&cfg.only, "only", "", "run only cases whose category contains this text, e.g. look-alike")
	flag.StringVar(&cfg.positive, "positive", "MISMATCH", "class counted as positive for precision/recall: MISMATCH or MATCH")
	flag.BoolVar(&cfg.warmup, "warmup", true, "send one untimed request first so model loading is not counted in the timings")
	flag.BoolVar(&cfg.resume, "resume", false, "keep answered cases already in -out and run only the rest")
	flag.IntVar(&cfg.workers, "workers", 1, "cases sent to Ollama at the same time; faster only if Ollama runs requests in parallel (OLLAMA_NUM_PARALLEL)")
	flag.Parse()

	cfg.positive = strings.ToUpper(cfg.positive)
	if cfg.positive != Match && cfg.positive != Mismatch {
		fatalf("-positive must be MATCH or MISMATCH")
	}
	if cfg.workers < 1 {
		fatalf("-workers must be at least 1")
	}
	if err := run(cfg); err != nil {
		fatalf("%v", err)
	}
}

func run(cfg config) error {
	cases, err := loadDataset(cfg.dataset)
	if err != nil {
		return err
	}
	all := cases
	if cfg.only != "" {
		var kept []Case
		for _, c := range cases {
			if strings.Contains(c.Category, cfg.only) {
				kept = append(kept, c)
			}
		}
		cases = kept
	}
	if cfg.limit > 0 && cfg.limit < len(cases) {
		cases = cases[:cfg.limit]
	}
	if len(cases) == 0 {
		return errors.New("no cases selected")
	}

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// abort also stops the run when Ollama keeps failing, so a crashed
	// server does not turn every remaining case into a failure.
	ctx, abort := context.WithCancel(sigCtx)
	defer abort()

	// Local image files are served on loopback so they go through the
	// same fetch-decode-resize path as an image URL in a catalog.
	files := newFileServer(cases)
	defer files.Close()

	// Each worker has its own judge behind its own recording proxy, so
	// every raw reply is matched to the case that asked for it. The proxy
	// only records Ollama's replies; requests and replies pass through
	// untouched.
	var workers []worker
	for range cfg.workers {
		rec, err := newRecorder(cfg.ollamaURL)
		if err != nil {
			return err
		}
		defer rec.Close()
		workers = append(workers, worker{
			judge: judge.NewOllama(rec.URL(), cfg.model, cfg.market, 1, cfg.judgeTimeout),
			rec:   rec,
		})
	}

	inspector := media.New(cfg.mediaTimeout, 10<<20, cfg.workers, true)
	inspector.PreviewSide = cfg.imageSide

	readyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err = workers[0].judge.Ready(readyCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("ollama at %s is not ready: %w\n  start it: docker-compose up -d ollama\n  pull the model: docker-compose exec ollama ollama pull %s", cfg.ollamaURL, err, cfg.model)
	}

	// Resume: keep the cases the model already answered.
	done := map[string]Result{}
	if cfg.resume {
		prev, err := loadResults(cfg.out)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("reading %s to resume: %w", cfg.out, err)
		}
		for _, r := range prev {
			if r.Status == StatusOK || r.Status == StatusInvalid {
				done[r.ID] = r
			}
		}
	}
	var results []Result
	var todo []Case
	for _, c := range cases {
		if r, ok := done[c.ID]; ok {
			results = append(results, r)
		} else {
			todo = append(todo, c)
		}
	}

	w, err := newResultWriter(cfg.out)
	if err != nil {
		return err
	}
	for _, r := range results {
		w.Write(r)
	}

	fmt.Printf("Image matching evaluation: model %s at %s, image side %d px, %d worker(s)\n", cfg.model, cfg.ollamaURL, cfg.imageSide, cfg.workers)
	fmt.Printf("Dataset %s: %d cases selected, %d already answered, %d to run\n\n", cfg.dataset, len(cases), len(results), len(todo))

	r := &runner{cfg: cfg, inspector: inspector, files: files}
	if cfg.warmup && len(todo) > 0 {
		// Not a case about to run: Ollama caches the previous prompt,
		// so warming up with it would make that case look fast.
		r.warmUp(ctx, workers[0], warmupCase(all, todo[:min(len(todo), cfg.workers)]))
	}

	// Workers take cases from jobs; this goroutine alone writes results.
	jobs := make(chan Case)
	out := make(chan Result)
	var wg sync.WaitGroup
	for _, wk := range workers {
		wg.Add(1)
		go func(wk worker) {
			defer wg.Done()
			for c := range jobs {
				res := r.evaluate(ctx, wk, c)
				if ctx.Err() != nil && res.Status != StatusOK {
					continue // cut off by Ctrl-C, not a real failure
				}
				out <- res
			}
		}(wk)
	}
	go func() {
		defer close(jobs)
		for _, c := range todo {
			select {
			case jobs <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { wg.Wait(); close(out) }()

	started := time.Now()
	n, failedInARow, ollamaDown := 0, 0, false
	for res := range out {
		res.Outcome = outcomeOf(res, cfg.positive)
		results = append(results, res)
		w.Write(res)
		n++
		printProgress(n, len(todo), res, started)
		if res.Status == StatusFailed {
			failedInARow++
		} else {
			failedInARow = 0
		}
		if failedInARow == maxFailedInARow && !ollamaDown {
			ollamaDown = true
			abort()
		}
	}
	runWall := time.Since(started)
	switch {
	case ollamaDown:
		fmt.Printf("\nStopped: %d requests in a row failed, so Ollama looks down (crashed, out of memory, restarting?).\n", maxFailedInARow)
		fmt.Println("Check `docker-compose logs ollama`, then run again with -resume: failed cases are retried.")
	case ctx.Err() != nil:
		fmt.Println("\nInterrupted: the summary covers the cases finished so far. Run again with -resume to continue.")
	}
	if err := w.Close(); err != nil {
		return err
	}
	// Rewrite in dataset order, so a resumed run's report reads in order.
	order := map[string]int{}
	for i, c := range cases {
		order[c.ID] = i
	}
	sort.SliceStable(results, func(i, j int) bool { return order[results[i].ID] < order[results[j].ID] })
	if err := writeResults(cfg.out, results); err != nil {
		return err
	}

	s := Summarize(results, cfg.positive)
	s.Workers, s.RunCases, s.RunWall = cfg.workers, n, runWall
	text := s.Text(cfg.model, cfg.positive)
	fmt.Println()
	fmt.Print(text)
	summaryPath := strings.TrimSuffix(cfg.out, filepath.Ext(cfg.out)) + "-summary.txt"
	if err := os.WriteFile(summaryPath, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Printf("\nPer-case report: %s\nSummary:         %s\n", cfg.out, summaryPath)
	return nil
}

// maxFailedInARow failed requests in a row stop the run.
const maxFailedInARow = 3

type runner struct {
	cfg       config
	inspector *media.Inspector
	files     *fileServer
}

// worker is one lane of requests to Ollama.
type worker struct {
	judge *judge.Ollama
	rec   *recorder
}

// prepare fetches the case's image and returns the preview the service
// would send to the model.
func (r *runner) prepare(ctx context.Context, c Case) ([]byte, time.Duration, error) {
	u := r.files.URL(c)
	start := time.Now()
	imgs := r.inspector.Inspect(ctx, []string{u}, map[string]bool{u: true})
	elapsed := time.Since(start)
	img := imgs[u]
	switch {
	case img == nil:
		return nil, elapsed, errors.New("image not inspected")
	case img.Error != "":
		return nil, elapsed, errors.New(img.Error)
	case len(img.Preview) == 0:
		return nil, elapsed, errors.New("no preview made")
	}
	return img.Preview, elapsed, nil
}

// warmupCase picks a dataset case other than the ones about to run, so
// the warm-up does not leave their prompt in Ollama's cache.
func warmupCase(all []Case, next []Case) Case {
	skip := map[string]bool{}
	for _, c := range next {
		skip[c.ID] = true
	}
	for i := len(all) - 1; i >= 0; i-- {
		if !skip[all[i].ID] {
			return all[i]
		}
	}
	return next[0]
}

func (r *runner) warmUp(ctx context.Context, wk worker, c Case) {
	preview, _, err := r.prepare(ctx, c)
	if err != nil {
		return
	}
	fmt.Print("Warming up (loading the model, not timed)... ")
	start := time.Now()
	wk.judge.Judge(ctx, []judge.Product{{Key: "warmup", Name: c.Name, Description: c.Description, Image: preview}})
	fmt.Printf("%.1fs\n\n", time.Since(start).Seconds())
}

func (r *runner) evaluate(ctx context.Context, wk worker, c Case) Result {
	res := Result{Case: c}

	preview, prep, err := r.prepare(ctx, c)
	res.ImagePrepMs = prep.Milliseconds()
	if err != nil {
		// Without an image the service's judge answers "match" by
		// definition, so the case is not sent: it would not measure the
		// model.
		res.Status = StatusImageFailed
		res.Error = err.Error()
		return res
	}

	p := judge.Product{Key: c.ID, Name: c.Name, Description: c.Description, Image: preview}
	wk.rec.Reset()
	start := time.Now()
	verdicts, errs := wk.judge.Judge(ctx, []judge.Product{p})
	res.InferenceMs = time.Since(start).Milliseconds()

	call := wk.rec.Last()
	res.RawResponse = call.Content
	res.OllamaTotalMs = call.TotalMs
	res.OllamaLoadMs = call.LoadMs

	v, ok := verdicts[c.ID]
	switch {
	case !call.Answered():
		// No usable reply from Ollama: connection refused, timeout,
		// HTTP error, model error.
		res.Status = StatusFailed
		res.Error = joinErrs(errs, call.Err)
	case !ok || !call.HasMatchField():
		// Ollama replied, but the answer is not the JSON the service
		// expects (or lacks the imageMatchesProduct boolean).
		res.Status = StatusInvalid
		res.Error = joinErrs(errs, "answer has no boolean imageMatchesProduct")
	default:
		res.Status = StatusOK
		res.Predicted = Mismatch
		if v.ImageMatchesProduct {
			res.Predicted = Match
		}
		res.Reason = v.ImageReason
	}
	return res
}

func printProgress(n, total int, r Result, started time.Time) {
	mark := "  "
	switch {
	case r.Status != StatusOK:
		mark = "!!"
	case r.Predicted != r.Expected:
		mark = "XX"
	}
	eta := ""
	if n < total {
		left := time.Duration(float64(time.Since(started)) / float64(n) * float64(total-n))
		eta = fmt.Sprintf("  eta %s", left.Round(time.Second))
	}
	got := r.Predicted
	if r.Status != StatusOK {
		got = r.Status
	}
	fmt.Printf("[%3d/%d] %s %s  %-28.28s expected %-8s got %-16s %5.1fs%s\n",
		n, total, mark, r.ID, r.Category, r.Expected, got, float64(r.InferenceMs)/1000, eta)
}

func joinErrs(errs []error, extra string) string {
	var parts []string
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	if len(parts) == 0 && extra != "" {
		parts = append(parts, extra)
	}
	return strings.Join(parts, "; ")
}

// fileServer serves the dataset's local image files on loopback.
type fileServer struct {
	srv   *httptest.Server
	paths map[string]string // case id -> local file
}

func newFileServer(cases []Case) *fileServer {
	fs := &fileServer{paths: map[string]string{}}
	for _, c := range cases {
		if !isURL(c.Image) {
			fs.paths[c.ID] = c.ImagePath
		}
	}
	fs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path, ok := fs.paths[strings.TrimPrefix(req.URL.Path, "/img/")]
		if !ok {
			http.NotFound(w, req)
			return
		}
		http.ServeFile(w, req, path)
	}))
	return fs
}

func (fs *fileServer) URL(c Case) string {
	if isURL(c.Image) {
		return c.Image
	}
	return fs.srv.URL + "/img/" + c.ID
}

func (fs *fileServer) Close() { fs.srv.Close() }

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	var n int
	if _, err := fmt.Sscan(envOr(k, ""), &n); err == nil {
		return n
	}
	return def
}

func fatalf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "imagematch: "+format+"\n", a...)
	os.Exit(1)
}
