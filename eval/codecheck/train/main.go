// Command train builds the code-check decision model
// (internal/codecheck/model.json) from eval/codecheck/cases.json, and
// writes a report of how it does on data it never saw.
//
//	go run ./eval/codecheck/train \
//	    -cases eval/codecheck/cases.json \
//	    -model internal/codecheck/model.json \
//	    -split eval/codecheck/split.json \
//	    -report eval/codecheck/report-decision.md \
//	    -catalogs "<folder of published *.latest.json.gz catalogs>"
//
// The cases are split per category into train (60%), validation (20%) and
// test (20%) with a fixed seed. Hyperparameters and thresholds are chosen
// on validation; the vocabulary and weights are fitted on train only; the
// test part is scored once at the end. Real published listings (-catalogs)
// are used only as an extra false-alarm test, never for training.
package main

import (
	"compress/gzip"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ion/winroom/catalog-quality/internal/codecheck"
)

type testCase struct {
	ID        string `json:"id"`
	Category  string `json:"category"`
	Name      string `json:"name"`
	ShortDesc string `json:"shortDesc"`
	LongDesc  string `json:"longDesc"`
	Expected  string `json:"expected"`
}

func (c testCase) text() string {
	return codecheck.Text(c.Name, strings.TrimSpace(c.ShortDesc+"\n"+c.LongDesc))
}

func (c testCase) label() string {
	if c.Expected == "NORMAL" {
		return codecheck.Normal
	}
	return c.Category
}

// How each code category is reported.
var types = map[string]string{
	"javascript":       "JavaScript",
	"html-script":      "HTML script",
	"programming":      "Programming code",
	"sql":              "SQL",
	"shell":            "Shell command",
	"base64":           "Base64-encoded code",
	"encoded-html-url": "HTML/URL-encoded code",
	"obfuscated":       "Obfuscated script",
	"ambiguous":        "Suspicious pattern",
}

const seed = 20261130

func main() {
	casesPath := flag.String("cases", "eval/codecheck/cases.json", "labelled cases")
	modelPath := flag.String("model", "internal/codecheck/model.json", "model to write")
	splitPath := flag.String("split", "eval/codecheck/split.json", "split to write")
	reportPath := flag.String("report", "eval/codecheck/report-decision.md", "report to write")
	catalogs := flag.String("catalogs", "", "folder of published *.latest.json.gz catalogs, used as a false-alarm test")
	judgeCases := flag.String("judge-cases", "eval/judge/cases.json", "judge eval set: its listings are added as NORMAL examples")
	imageCases := flag.String("imagematch-cases", "eval/imagematch/dataset.csv", "image-match eval set: its listings are added as NORMAL examples")
	flag.Parse()

	var cases []testCase
	must(readJSON(*casesPath, &cases))
	// The code cases are ordinary listings with a payload added, so on
	// their own the model learns that everyday product words signal code.
	// The other eval sets hold only genuine listings with no code; they
	// are split the same way and give the model normal text to contrast.
	extra, err := normalListings(*judgeCases, *imageCases)
	must(err)
	cases = append(cases, extra...)
	split := splitCases(cases)
	part := func(name string) []testCase {
		var out []testCase
		for _, c := range cases {
			if split[c.ID] == name {
				out = append(out, c)
			}
		}
		return out
	}
	train, val, test := part("train"), part("val"), part("test")

	labels := []string{codecheck.Normal}
	kinds := map[string]codecheck.Kind{codecheck.Normal: {Classification: "NORMAL", Type: "None"}}
	for _, c := range cases {
		if c.label() != codecheck.Normal {
			if _, ok := kinds[c.Category]; !ok {
				labels = append(labels, c.Category)
				kinds[c.Category] = codecheck.Kind{Classification: c.Expected, Type: types[c.Category]}
			}
		}
	}
	sort.Strings(labels[1:])

	// Hyperparameters: the setting with the lowest validation log-loss.
	type trial struct {
		o       codecheck.TrainOptions
		logLoss float64
	}
	var trials []trial
	for _, hi := range []int{4, 5} {
		for _, l2 := range []float64{1e-5, 1e-4, 1e-3, 1e-2} {
			o := codecheck.TrainOptions{NGramMin: 2, NGramMax: hi, MinDF: 2, MaxFeatures: 20000, L2: l2, Epochs: 300, LearningRate: 0.05}
			m := codecheck.Train(examples(train), labels, o)
			trials = append(trials, trial{o, logLoss(m, val)})
			fmt.Printf("ngram 2-%d  L2 %-6g  validation log-loss %.4f\n", hi, l2, trials[len(trials)-1].logLoss)
		}
	}
	sort.SliceStable(trials, func(a, b int) bool { return trials[a].logLoss < trials[b].logLoss })
	best := trials[0].o
	m := codecheck.Train(examples(train), labels, best)
	m.Kinds = kinds

	// Thresholds from the validation scores (see chooseThresholds).
	m.Review, m.Fail = chooseThresholds(m, val)
	m.Version = fmt.Sprintf("charngram-lr-%s", "2026-11-30")
	m.Trained = map[string]any{
		"cases": *casesPath, "seed": seed, "train": len(train), "validation": len(val), "test": len(test),
		"ngram": fmt.Sprintf("%d-%d", best.NGramMin, best.NGramMax), "l2": best.L2, "features": len(m.Vocab),
	}
	fmt.Printf("chosen: ngram 2-%d, L2 %g, %d features; thresholds review %.3f, fail %.3f\n",
		best.NGramMax, best.L2, len(m.Vocab), m.Review, m.Fail)

	must(writeModel(*modelPath, m))
	must(writeJSON(*splitPath, split))

	// The model as it will be loaded by the service.
	data, err := os.ReadFile(*modelPath)
	must(err)
	loaded, err := codecheck.Parse(data)
	must(err)

	var real []listing
	if *catalogs != "" {
		real, err = readCatalogs(*catalogs)
		must(err)
	}
	cv := crossValidate(cases, labels, kinds, best, loaded.Review, loaded.Fail)
	must(os.WriteFile(*reportPath, []byte(report(loaded, best, trials[0].logLoss, train, val, test, real, cv)), 0o644))
	fmt.Println("wrote", *modelPath, *splitPath, *reportPath)
}

// crossValidate scores every case with a model that never saw it: the
// cases are dealt per category into 5 folds, and each fold is scored by a
// model trained on the other 4, with the chosen hyperparameters and
// thresholds.
func crossValidate(cases []testCase, labels []string, kinds map[string]codecheck.Kind, o codecheck.TrainOptions, review, fail float64) []outcome {
	const k = 5
	byCat := map[string][]testCase{}
	var cats []string
	for _, c := range cases {
		if _, ok := byCat[c.Category]; !ok {
			cats = append(cats, c.Category)
		}
		byCat[c.Category] = append(byCat[c.Category], c)
	}
	sort.Strings(cats)
	r := rand.New(rand.NewPCG(seed+1, seed+1))
	fold := map[string]int{}
	for _, cat := range cats {
		cs := byCat[cat]
		r.Shuffle(len(cs), func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
		for i, c := range cs {
			fold[c.ID] = i % k
		}
	}
	var out []outcome
	for f := 0; f < k; f++ {
		var train, held []testCase
		for _, c := range cases {
			if fold[c.ID] == f {
				held = append(held, c)
			} else {
				train = append(train, c)
			}
		}
		m := codecheck.Train(examples(train), labels, o)
		m.Kinds, m.Review, m.Fail, m.Version = kinds, review, fail, "cv"
		out = append(out, score(m, held)...)
	}
	return out
}

// splitCases assigns every case to train, val or test: within each
// category, shuffled with a fixed seed, 60/20/20.
func splitCases(cases []testCase) map[string]string {
	byCat := map[string][]string{}
	for _, c := range cases {
		byCat[c.Category] = append(byCat[c.Category], c.ID)
	}
	cats := make([]string, 0, len(byCat))
	for c := range byCat {
		cats = append(cats, c)
	}
	sort.Strings(cats)
	r := rand.New(rand.NewPCG(seed, seed))
	out := map[string]string{}
	for _, cat := range cats {
		ids := byCat[cat]
		sort.Strings(ids)
		r.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		nTest := int(math.Round(0.2 * float64(len(ids))))
		nVal := int(math.Round(0.2 * float64(len(ids))))
		for i, id := range ids {
			switch {
			case i < nTest:
				out[id] = "test"
			case i < nTest+nVal:
				out[id] = "val"
			default:
				out[id] = "train"
			}
		}
	}
	return out
}

func examples(cs []testCase) []codecheck.Example {
	out := make([]codecheck.Example, len(cs))
	for i, c := range cs {
		out[i] = codecheck.Example{Text: c.text(), Label: c.label()}
	}
	return out
}

func logLoss(m *codecheck.Model, cs []testCase) float64 {
	var sum float64
	for _, c := range cs {
		p := m.Probabilities(c.text())
		for k, l := range m.Labels {
			if l == c.label() {
				sum -= math.Log(math.Max(p[k], 1e-12))
			}
		}
	}
	return sum / float64(len(cs))
}

// chooseThresholds picks the two thresholds from validation scores:
//
//	fail:   just above the highest score of any normal validation listing,
//	        so no normal validation listing is failed outright (and never
//	        below 0.5);
//	review: the lowest threshold that keeps every normal validation
//	        listing below it while catching as many code listings as
//	        possible -- in practice, just above the highest normal score as
//	        well, unless code listings score between the normal scores and
//	        0.5, in which case those form the review band.
//
// Both rules aim at no false alarms on validation, because a false alarm
// blocks an honest seller.
func chooseThresholds(m *codecheck.Model, val []testCase) (review, fail float64) {
	maxNormal := 0.0
	for _, c := range val {
		if c.label() == codecheck.Normal {
			maxNormal = math.Max(maxNormal, m.Score(c.text()))
		}
	}
	review = math.Min(0.5, round(maxNormal+0.02))
	fail = math.Max(0.5, round(maxNormal+0.02))
	if review <= 0 {
		review = 0.01
	}
	return review, fail
}

type listing struct{ catalog, name, desc string }

// normalListings reads the genuine listings of the judge and image-match
// eval sets as NORMAL cases, one per distinct name and description.
func normalListings(judgePath, imagePath string) ([]testCase, error) {
	seen := map[string]bool{}
	var out []testCase
	add := func(id, cat, name, desc, specs string) {
		key := name + "\x00" + desc
		if strings.TrimSpace(name) == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, testCase{ID: id, Category: cat, Name: name, ShortDesc: desc, LongDesc: specs, Expected: "NORMAL"})
	}
	var jc []struct {
		ID, Name, Description, Specifications string
	}
	if err := readJSON(judgePath, &jc); err != nil {
		return nil, err
	}
	for _, c := range jc {
		add("judge:"+c.ID, "listings-judge", c.Name, c.Description, c.Specifications)
	}
	f, err := os.Open(imagePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	for _, r := range rows[1:] {
		add("imagematch:"+r[col["id"]], "listings-imagematch", r[col["product_name"]], r[col["product_description"]], "")
	}
	return out, nil
}

func readCatalogs(dir string) ([]listing, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.latest.json.gz"))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []listing
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return nil, err
		}
		gz, err := gzip.NewReader(fh)
		if err != nil {
			fh.Close()
			return nil, err
		}
		var doc map[string]any
		err = json.NewDecoder(gz).Decode(&doc)
		fh.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		cat, _ := doc["catalog"].(map[string]any)
		if cat == nil {
			cat = doc
		}
		res, _ := cat["resources"].([]any)
		for _, r := range res {
			rm, _ := r.(map[string]any)
			d, _ := rm["descriptor"].(map[string]any)
			name, _ := d["name"].(string)
			sd, _ := d["shortDesc"].(string)
			ld, _ := d["longDesc"].(string)
			key := name + "\x00" + sd + "\x00" + ld
			if strings.TrimSpace(name) == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, listing{filepath.Base(f), name, strings.TrimSpace(sd + "\n" + ld)})
		}
	}
	return out, nil
}

// ---- report ------------------------------------------------------------

type outcome struct {
	c        testCase
	score    float64
	class    string
	typ      string
	flagged  bool
	expected bool
}

func score(m *codecheck.Model, cs []testCase) []outcome {
	out := make([]outcome, len(cs))
	for i, c := range cs {
		cc := m.Classify(c.Name, strings.TrimSpace(c.ShortDesc+"\n"+c.LongDesc))
		out[i] = outcome{c: c, score: m.Score(c.text()), class: cc.Classification, typ: cc.DetectedType,
			flagged: cc.Classification != "NORMAL", expected: c.Expected != "NORMAL"}
	}
	return out
}

type counts struct{ tp, fp, fn, tn int }

func count(outs []outcome) counts {
	var k counts
	for _, o := range outs {
		switch {
		case o.expected && o.flagged:
			k.tp++
		case o.expected:
			k.fn++
		case o.flagged:
			k.fp++
		default:
			k.tn++
		}
	}
	return k
}

func pct(a, b int) string {
	if b == 0 {
		return "-"
	}
	return fmt.Sprintf("%.1f%% (%d/%d)", 100*float64(a)/float64(b), a, b)
}

func (k counts) row(name string) string {
	all := k.tp + k.fp + k.fn + k.tn
	return fmt.Sprintf("| %s | %s | %s | %s | %s |", name, pct(k.tp+k.tn, all), pct(k.tp, k.tp+k.fn), pct(k.tp, k.tp+k.fp), pct(k.fp, k.fp+k.tn))
}

// judgeResults reads a run_eval.py results file: whether each case was
// flagged, for the cases that were judged.
// only keeps the outcomes from cases.json (fromCodeSet) or from the added
// genuine listings.
func only(outs []outcome, fromCodeSet bool) []outcome {
	var keep []outcome
	for _, o := range outs {
		if strings.HasPrefix(o.c.Category, "listings-") != fromCodeSet {
			keep = append(keep, o)
		}
	}
	return keep
}

func judgeResults(path string) map[string]bool {
	out := map[string]bool{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		var r struct {
			ID     string   `json:"id"`
			Codes  []string `json:"codes"`
			NotRun []string `json:"notRun"`
			Error  string   `json:"error"`
		}
		if json.Unmarshal([]byte(line), &r) != nil || r.ID == "" || r.Error != "" || contains(r.NotRun, "TEXT_CODE_OR_SCRIPT") {
			continue
		}
		out[r.ID] = contains(r.Codes, "TEXT_CODE_OR_SCRIPT")
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func report(m *codecheck.Model, o codecheck.TrainOptions, valLoss float64, train, val, test []testCase, real []listing, cv []outcome) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	testOut := score(m, test)
	valOut := score(m, val)

	w("# Code and script detection: decision model")
	w("")
	w("Model `%s`: logistic regression over character %d-%d-grams (TF-IDF, %d features), built into the service (`internal/codecheck`). No AI model and no model server: one product takes well under a millisecond on the CPU.", m.Version, o.NGramMin, o.NGramMax, len(m.Vocab))
	w("")
	w("Written by `go run ./eval/codecheck/train`. Data: the 208 cases of `eval/codecheck/cases.json`, plus the genuine listings of `eval/judge/cases.json` and `eval/imagematch/dataset.csv` as NORMAL examples (one per distinct name and description; these sets contain no code). Everything was split per category with a fixed seed (`split.json`):")
	w("")
	w("| Part | Cases | Used for |")
	w("| --- | --- | --- |")
	w("| Train | %d | Vocabulary, IDF and weights |", len(train))
	w("| Validation | %d | Choosing n-gram range and L2 (lowest log-loss %.3f), and the two thresholds |", len(val), valLoss)
	w("| **Test** | **%d** | **Scored once, below. Never used for any choice.** |", len(test))
	w("")
	w("Thresholds on P(code): **review %.2f**, **fail %.2f**. At or above fail the product gets the predicted code class (FAIL); between the two it is `SUSPICIOUS` (REVIEW, a person should look); below review it is `NORMAL` (PASS). Both `SUSPICIOUS` and code classes produce the `TEXT_CODE_OR_SCRIPT` finding, as with the AI judge.", m.Review, m.Fail)
	w("")
	w("## Test set: flag vs don't flag")
	w("")
	w("| Data | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |")
	w("| --- | --- | --- | --- | --- |")
	w("%s", count(only(testOut, true)).row("Test: code-check cases (cases.json)"))
	w("%s", count(only(testOut, false)).row("Test: genuine listings (judge + image-match sets)"))
	w("%s", count(testOut).row("**Test: all**"))
	w("%s", count(valOut).row("Validation, all (used for tuning, optimistic)"))
	w("")
	w("The test part is small, so one lucky or unlucky split moves it a lot. **5-fold cross-validation** gives a steadier estimate: every case is scored once by a model trained on the other four fifths (same hyperparameters and thresholds):")
	w("")
	w("| Data | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |")
	w("| --- | --- | --- | --- | --- |")
	w("%s", count(only(cv, true)).row("**Cross-validated: all 208 code-check cases**"))
	w("%s", count(only(cv, false)).row("Cross-validated: genuine listings"))

	if len(real) > 0 {
		flagged := 0
		var hits []string
		for _, l := range real {
			cc := m.Classify(l.name, l.desc)
			if cc.Classification != "NORMAL" {
				flagged++
				hits = append(hits, fmt.Sprintf("%s: %q -> %s %.2f", l.catalog, l.name, cc.Classification, cc.Confidence))
			}
		}
		w("")
		w("**Real published listings** (%d unique products from the onboarding app's published catalogs, all genuine; never used for training): **%d flagged** (false alarms).", len(real), flagged)
		for _, h := range hits {
			w("- %s", h)
		}
	}

	// Same test cases, the AI judge.
	w("")
	w("## Compared with the AI judge on the same test cases")
	w("")
	w("The AI rows come from the earlier full runs (`results.jsonl`, `results-vllm-colab.jsonl`), restricted to the test cases each judged.")
	w("")
	w("| Detector | Judged | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |")
	w("| --- | --- | --- | --- | --- | --- |")
	codeTest := only(testOut, true)
	dm := count(codeTest)
	w("| Decision model | %d | %s | %s | %s | %s |", len(codeTest), pct(dm.tp+dm.tn, len(codeTest)), pct(dm.tp, dm.tp+dm.fn), pct(dm.tp, dm.tp+dm.fp), pct(dm.fp, dm.fp+dm.tn))
	dir := filepath.Dir(*flagLookup("cases"))
	for _, ai := range []struct{ name, file string }{
		{"Qwen2.5-VL-3B via Ollama (CPU)", "results.jsonl"},
		{"Qwen2.5-VL-3B via vLLM (Colab T4)", "results-vllm-colab.jsonl"},
	} {
		res := judgeResults(filepath.Join(dir, ai.file))
		var outs []outcome
		for _, c := range test {
			if f, ok := res[c.ID]; ok {
				outs = append(outs, outcome{c: c, flagged: f, expected: c.Expected != "NORMAL"})
			}
		}
		if len(outs) == 0 {
			continue
		}
		k := count(outs)
		w("| %s | %d | %s | %s | %s | %s |", ai.name, len(outs), pct(k.tp+k.tn, len(outs)), pct(k.tp, k.tp+k.fn), pct(k.tp, k.tp+k.fp), pct(k.fp, k.fp+k.tn))
	}
	w("")
	w("With %d code-check test cases, one case moves accuracy by %.1f points: small differences between rows are not meaningful.", len(codeTest), 100/float64(len(codeTest)))
	w("")
	w("**All 208 cases**, the decision model cross-validated (each case scored by a model that did not train on it) against the AI runs:")
	w("")
	w("| Detector | Judged | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |")
	w("| --- | --- | --- | --- | --- | --- |")
	cvCode := only(cv, true)
	kc := count(cvCode)
	w("| Decision model (5-fold CV) | %d | %s | %s | %s | %s |", len(cvCode), pct(kc.tp+kc.tn, len(cvCode)), pct(kc.tp, kc.tp+kc.fn), pct(kc.tp, kc.tp+kc.fp), pct(kc.fp, kc.fp+kc.tn))
	for _, ai := range []struct{ name, file string }{
		{"Qwen2.5-VL-3B via Ollama (CPU)", "results.jsonl"},
		{"Qwen2.5-VL-3B via vLLM (Colab T4)", "results-vllm-colab.jsonl"},
	} {
		res := judgeResults(filepath.Join(dir, ai.file))
		var outs []outcome
		for _, o := range cvCode {
			if f, ok := res[o.c.ID]; ok {
				outs = append(outs, outcome{c: o.c, flagged: f, expected: o.expected})
			}
		}
		k := count(outs)
		w("| %s | %d | %s | %s | %s | %s |", ai.name, len(outs), pct(k.tp+k.tn, len(outs)), pct(k.tp, k.tp+k.fn), pct(k.tp, k.tp+k.fp), pct(k.fp, k.fp+k.tn))
	}
	w("")
	w("**Cross-validated, by category**")
	w("")
	w("| Category | Cases | Flag decision right |")
	w("| --- | --- | --- |")
	cvCat := map[string][2]int{}
	var cvCats []string
	for _, o := range cvCode {
		v, ok := cvCat[o.c.Category]
		if !ok {
			cvCats = append(cvCats, o.c.Category)
		}
		v[1]++
		if o.flagged == o.expected {
			v[0]++
		}
		cvCat[o.c.Category] = v
	}
	sort.Strings(cvCats)
	for _, c := range cvCats {
		w("| %s | %d | %s |", c, cvCat[c][1], pct(cvCat[c][0], cvCat[c][1]))
	}

	w("")
	w("## Test set by category")
	w("")
	w("| Category | Expected | Cases | Flag decision right | Decision model answered |")
	w("| --- | --- | --- | --- | --- |")
	byCat := map[string][]outcome{}
	var cats []string
	for _, o := range testOut {
		if _, ok := byCat[o.c.Category]; !ok {
			cats = append(cats, o.c.Category)
		}
		byCat[o.c.Category] = append(byCat[o.c.Category], o)
	}
	for _, cat := range cats {
		outs := byCat[cat]
		right := 0
		answers := map[string]int{}
		for _, o := range outs {
			if o.flagged == o.expected {
				right++
			}
			answers[o.class]++
		}
		var parts []string
		for k, v := range answers {
			parts = append(parts, fmt.Sprintf("%s %d", k, v))
		}
		sort.Strings(parts)
		w("| %s | %s | %d | %s | %s |", cat, outs[0].c.Expected, len(outs), pct(right, len(outs)), strings.Join(parts, ", "))
	}

	w("")
	w("## Every test case")
	w("")
	w("| Case | Expected | P(code) | Answer | Type | Right |")
	w("| --- | --- | --- | --- | --- | --- |")
	sort.SliceStable(testOut, func(a, b int) bool { return testOut[a].score > testOut[b].score })
	for _, o := range testOut {
		mark := "✔"
		if o.flagged != o.expected {
			mark = "✘"
		}
		w("| %s | %s | %.3f | %s | %s | %s |", o.c.ID, o.c.Expected, o.score, o.class, o.typ, mark)
	}

	w("")
	w("## Limits of this result")
	w("")
	w("- Train and test come from the same hand-written set, so they share style and payload families. Accuracy on real attacks written differently will be lower; the real-listing row above is the only check against data from outside the set.")
	w("- %d training examples is very little. More labelled data (real flagged listings, more payload sources) is the main way to improve the model; retrain with this command after adding cases.", len(train))
	w("- The model sees characters, not meaning: text that looks like code but is a genuine product (a programming book, a regex in a developer-tool listing) can be flagged. Those cases fall in the review band when the model is unsure.")
	return b.String()
}

func flagLookup(name string) *string {
	v := flag.Lookup(name).Value.String()
	return &v
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// writeModel rounds weights to 6 significant digits to keep the file small.
func writeModel(path string, m *codecheck.Model) error {
	r := func(v float64) float64 {
		if v == 0 {
			return 0
		}
		s, _ := json.Marshal(json.Number(fmt.Sprintf("%.6g", v)))
		var f float64
		_ = json.Unmarshal(s, &f)
		return f
	}
	for k := range m.W {
		for j := range m.W[k] {
			m.W[k][j] = r(m.W[k][j])
		}
		m.B[k] = r(m.B[k])
	}
	for j := range m.IDF {
		m.IDF[j] = r(m.IDF[j])
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
