package main

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	Match    = "MATCH"
	Mismatch = "MISMATCH"

	// StatusOK: the model answered with a valid verdict; counted in the
	// accuracy numbers.
	StatusOK = "OK"
	// StatusInvalid: the model answered, but not with the expected JSON.
	StatusInvalid = "INVALID_RESPONSE"
	// StatusFailed: the request to Ollama failed (unreachable, timeout,
	// HTTP or model error).
	StatusFailed = "REQUEST_FAILED"
	// StatusImageFailed: the image could not be fetched or decoded, so
	// the model was not asked. A dataset problem, not a model error.
	StatusImageFailed = "IMAGE_FAILED"
)

// Case is one labelled row of the dataset.
type Case struct {
	ID          string
	Category    string
	Difficulty  string
	Name        string
	Description string
	Image       string // as written in the dataset: URL or path
	ImagePath   string // Image resolved against the dataset's folder, for local files
	Expected    string // MATCH or MISMATCH, labelled by a person
	ImageShows  string // what a person saw in the image
	Notes       string
}

// Result is one case's outcome; one row of the CSV report.
type Result struct {
	Case
	Status        string
	Predicted     string // MATCH, MISMATCH, or empty when Status != OK
	Outcome       string // TP, TN, FP, FN, or empty when Status != OK
	InferenceMs   int64  // wall time of the judge call
	OllamaTotalMs int64  // Ollama's own total_duration
	OllamaLoadMs  int64  // part of it spent loading the model
	ImagePrepMs   int64  // fetching and resizing the image
	Reason        string // the model's imageReason
	RawResponse   string // the model's raw answer
	Error         string
}

// Correct is "YES"/"NO" for answered cases, "" otherwise.
func (r Result) Correct() string {
	if r.Status != StatusOK {
		return ""
	}
	if r.Predicted == r.Expected {
		return "YES"
	}
	return "NO"
}

var datasetColumns = []string{"id", "category", "difficulty", "product_name", "product_description", "image", "expected", "image_shows", "notes"}

func loadDataset(path string) ([]Case, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(rows) < 2 {
		return nil, fmt.Errorf("%s: no cases", path)
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.TrimSpace(strings.ToLower(h))] = i
	}
	for _, h := range []string{"id", "product_name", "product_description", "image", "expected"} {
		if _, ok := col[h]; !ok {
			return nil, fmt.Errorf("%s: missing column %q (want %v)", path, h, datasetColumns)
		}
	}
	get := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	dir := filepath.Dir(path)
	seen := map[string]bool{}
	var cases []Case
	for n, row := range rows[1:] {
		line := n + 2
		c := Case{
			ID: get(row, "id"), Category: get(row, "category"), Difficulty: get(row, "difficulty"),
			Name: get(row, "product_name"), Description: get(row, "product_description"),
			Image: get(row, "image"), Expected: strings.ToUpper(get(row, "expected")),
			ImageShows: get(row, "image_shows"), Notes: get(row, "notes"),
		}
		if c.ID == "" || c.Name == "" || c.Image == "" {
			return nil, fmt.Errorf("%s line %d: id, product_name and image are required", path, line)
		}
		if seen[c.ID] {
			return nil, fmt.Errorf("%s line %d: duplicate id %s", path, line, c.ID)
		}
		seen[c.ID] = true
		if c.Expected != Match && c.Expected != Mismatch {
			return nil, fmt.Errorf("%s line %d: expected must be MATCH or MISMATCH, got %q", path, line, c.Expected)
		}
		if !isURL(c.Image) {
			c.ImagePath = c.Image
			if !filepath.IsAbs(c.ImagePath) {
				c.ImagePath = filepath.Join(dir, c.ImagePath)
			}
			if _, err := os.Stat(c.ImagePath); err != nil {
				return nil, fmt.Errorf("%s line %d: image file: %w", path, line, err)
			}
		}
		cases = append(cases, c)
	}
	return cases, nil
}

var resultColumns = []string{
	"id", "category", "difficulty", "product_name", "product_description", "image", "image_shows",
	"expected", "predicted", "correct", "outcome", "status",
	"inference_ms", "ollama_total_ms", "ollama_load_ms", "image_prep_ms",
	"model_reason", "model_response", "error",
}

func resultRow(r Result) []string {
	i := func(n int64) string { return strconv.FormatInt(n, 10) }
	return []string{
		r.ID, r.Category, r.Difficulty, r.Name, r.Description, r.Image, r.ImageShows,
		r.Expected, r.Predicted, r.Correct(), r.Outcome, r.Status,
		i(r.InferenceMs), i(r.OllamaTotalMs), i(r.OllamaLoadMs), i(r.ImagePrepMs),
		r.Reason, r.RawResponse, r.Error,
	}
}

// resultWriter appends rows as cases finish, so a crash loses nothing.
type resultWriter struct {
	f *os.File
	w *csv.Writer
}

func newResultWriter(path string) (*resultWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	w := csv.NewWriter(f)
	w.Write(resultColumns)
	w.Flush()
	return &resultWriter{f: f, w: w}, nil
}

func (rw *resultWriter) Write(r Result) {
	rw.w.Write(resultRow(r))
	rw.w.Flush()
}

func (rw *resultWriter) Close() error {
	rw.w.Flush()
	if err := rw.w.Error(); err != nil {
		rw.f.Close()
		return err
	}
	return rw.f.Close()
}

func writeResults(path string, results []Result) error {
	w, err := newResultWriter(path)
	if err != nil {
		return err
	}
	for _, r := range results {
		w.Write(r)
	}
	return w.Close()
}

func loadResults(path string) ([]Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[h] = i
	}
	var out []Result
	for _, row := range rows[1:] {
		get := func(name string) string {
			if i, ok := col[name]; ok && i < len(row) {
				return row[i]
			}
			return ""
		}
		n := func(name string) int64 { v, _ := strconv.ParseInt(get(name), 10, 64); return v }
		out = append(out, Result{
			Case: Case{
				ID: get("id"), Category: get("category"), Difficulty: get("difficulty"),
				Name: get("product_name"), Description: get("product_description"),
				Image: get("image"), ImageShows: get("image_shows"), Expected: get("expected"),
			},
			Status: get("status"), Predicted: get("predicted"), Outcome: get("outcome"),
			InferenceMs: n("inference_ms"), OllamaTotalMs: n("ollama_total_ms"),
			OllamaLoadMs: n("ollama_load_ms"), ImagePrepMs: n("image_prep_ms"),
			Reason: get("model_reason"), RawResponse: get("model_response"), Error: get("error"),
		})
	}
	return out, nil
}
