package main

import (
	"math"
	"path/filepath"
	"testing"
)

func res(expected, predicted, status string, ms int64) Result {
	return Result{Case: Case{Category: "c", Expected: expected}, Predicted: predicted, Status: status, InferenceMs: ms}
}

func TestSummarize(t *testing.T) {
	results := []Result{
		res(Mismatch, Mismatch, StatusOK, 1000), // TP
		res(Mismatch, Mismatch, StatusOK, 2000), // TP
		res(Mismatch, Match, StatusOK, 3000),    // FN
		res(Match, Match, StatusOK, 4000),       // TN
		res(Match, Match, StatusOK, 5000),       // TN
		res(Match, Mismatch, StatusOK, 6000),    // FP
		res(Match, "", StatusInvalid, 7000),
		res(Mismatch, "", StatusFailed, 0),
		res(Match, "", StatusImageFailed, 0),
	}
	s := Summarize(results, Mismatch)
	if s.TP != 2 || s.TN != 2 || s.FP != 1 || s.FN != 1 {
		t.Fatalf("confusion = TP%d TN%d FP%d FN%d, want 2 2 1 1", s.TP, s.TN, s.FP, s.FN)
	}
	if s.Answered != 6 || s.Invalid != 1 || s.Failed != 1 || s.ImageFailed != 1 {
		t.Fatalf("counts = %+v", s)
	}
	near := func(name string, got, want float64) {
		if math.Abs(got-want) > 1e-9 {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	near("accuracy", s.Accuracy, 4.0/6)
	near("precision", s.Precision, 2.0/3)
	near("recall", s.Recall, 2.0/3)
	near("f1", s.F1, 2.0/3)
	near("strict accuracy", s.StrictAccuracy, 4.0/8)
	// Timings cover answered and invalid calls only.
	near("mean ms", s.MeanMs, 4000)
	near("median ms", s.MedianMs, 4000)
	near("max ms", s.MaxMs, 7000)

	// Swapping the positive class swaps TP<->TN and FP<->FN.
	m := Summarize(results, Match)
	if m.TP != 2 || m.TN != 2 || m.FP != 1 || m.FN != 1 {
		t.Fatalf("MATCH-positive confusion = TP%d TN%d FP%d FN%d", m.TP, m.TN, m.FP, m.FN)
	}
}

func TestUndefinedMetrics(t *testing.T) {
	s := Summarize([]Result{res(Match, Match, StatusOK, 1)}, Mismatch)
	if !math.IsNaN(s.Precision) || !math.IsNaN(s.Recall) || !math.IsNaN(s.F1) {
		t.Fatalf("with no positives, precision/recall/F1 should be n/a: %+v", s)
	}
}

func TestDatasetLabels(t *testing.T) {
	cases, err := loadDataset("dataset.csv")
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 100 {
		t.Fatalf("dataset has %d cases, want at least 100", len(cases))
	}
	n := map[string]int{}
	for _, c := range cases {
		n[c.Expected]++
	}
	if n[Match] == 0 || n[Mismatch] == 0 {
		t.Fatalf("dataset needs both classes: %v", n)
	}
}

func TestResultsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.csv")
	in := []Result{{Case: Case{ID: "001", Expected: Match, Name: "a, \"b\""}, Status: StatusOK, Predicted: Mismatch,
		Outcome: "FP", InferenceMs: 1234, RawResponse: "{\"imageMatchesProduct\": false}"}}
	if err := writeResults(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := loadResults(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].ID != "001" || out[0].Name != in[0].Name || out[0].InferenceMs != 1234 ||
		out[0].RawResponse != in[0].RawResponse || out[0].Outcome != "FP" {
		t.Fatalf("round trip = %+v", out)
	}
}

func TestCallClassification(t *testing.T) {
	for _, tc := range []struct {
		c                 call
		answered, matchOK bool
	}{
		{call{Seen: true, Status: 200, Content: `{"imageMatchesProduct": true, "imageReason": "x"}`}, true, true},
		{call{Seen: true, Status: 200, Content: `{"imageMatchesProduct": false}`}, true, true},
		{call{Seen: true, Status: 200, Content: `{"imageReason": "no verdict field"}`}, true, false},
		{call{Seen: true, Status: 200, Content: `{"imageMatchesProduct": "yes"}`}, true, false},
		{call{Seen: true, Status: 200, Content: `The image shows shoes.`}, true, false},
		{call{Seen: true, Status: 200, Content: ``}, false, false},
		{call{Seen: true, Status: 500, Err: "model runner crashed"}, false, false},
		{call{Seen: true, Status: 502, Err: "connection refused"}, false, false},
		{call{}, false, false},
	} {
		if got := tc.c.Answered(); got != tc.answered {
			t.Errorf("%+v: Answered = %v, want %v", tc.c, got, tc.answered)
		}
		if got := tc.c.HasMatchField(); got != tc.matchOK {
			t.Errorf("%+v: HasMatchField = %v, want %v", tc.c, got, tc.matchOK)
		}
	}
}
