package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// outcomeOf places an answered case in the confusion matrix. positive is
// the class precision and recall are about (MISMATCH by default: the
// check exists to catch wrong images).
func outcomeOf(r Result, positive string) string {
	if r.Status != StatusOK {
		return ""
	}
	switch predPos, expPos := r.Predicted == positive, r.Expected == positive; {
	case predPos && expPos:
		return "TP"
	case !predPos && !expPos:
		return "TN"
	case predPos:
		return "FP"
	default:
		return "FN"
	}
}

// Summary is the evaluation's result.
type Summary struct {
	Total, Answered, Invalid, Failed, ImageFailed int
	TP, TN, FP, FN                                int

	Accuracy, Precision, Recall, F1 float64 // NaN when undefined
	// StrictAccuracy counts invalid answers and failed requests as wrong:
	// right answers out of every case the model was asked about.
	StrictAccuracy float64

	// Timings of model calls that got an answer (OK or invalid), in ms.
	TimedCalls                                          int
	MeanMs, MedianMs, P95Ms, MinMs, MaxMs, OllamaMeanMs float64
	ImagePrepMeanMs                                     float64

	ByCategory []Group

	// This run's wall-clock time, set by the caller (not by Summarize):
	// with several workers the per-call times above overlap, so
	// throughput is RunWall / RunCases.
	Workers  int
	RunCases int
	RunWall  time.Duration
}

// Group is the accuracy for one dataset category.
type Group struct {
	Name                     string
	Expected                 string
	Cases, Answered, Correct int
	Unanswered               int
}

// Summarize computes every metric from the per-case results.
func Summarize(results []Result, positive string) Summary {
	s := Summary{Total: len(results)}
	var times, ollama, prep []float64
	groups := map[string]*Group{}
	var order []string
	for _, r := range results {
		g := groups[r.Category]
		if g == nil {
			g = &Group{Name: r.Category, Expected: r.Expected}
			groups[r.Category] = g
			order = append(order, r.Category)
		}
		if g.Expected != r.Expected {
			g.Expected = "mixed"
		}
		g.Cases++
		if r.Status != StatusImageFailed {
			prep = append(prep, float64(r.ImagePrepMs))
		}
		switch r.Status {
		case StatusOK:
			s.Answered++
			g.Answered++
			if r.Predicted == r.Expected {
				g.Correct++
			}
			switch outcomeOf(r, positive) {
			case "TP":
				s.TP++
			case "TN":
				s.TN++
			case "FP":
				s.FP++
			case "FN":
				s.FN++
			}
		case StatusInvalid:
			s.Invalid++
			g.Unanswered++
		case StatusFailed:
			s.Failed++
			g.Unanswered++
		default:
			s.ImageFailed++
			g.Unanswered++
		}
		if r.Status == StatusOK || r.Status == StatusInvalid {
			times = append(times, float64(r.InferenceMs))
			if r.OllamaTotalMs > 0 {
				ollama = append(ollama, float64(r.OllamaTotalMs))
			}
		}
	}

	s.Accuracy = ratio(s.TP+s.TN, s.Answered)
	s.Precision = ratio(s.TP, s.TP+s.FP)
	s.Recall = ratio(s.TP, s.TP+s.FN)
	if !math.IsNaN(s.Precision) && !math.IsNaN(s.Recall) && s.Precision+s.Recall > 0 {
		s.F1 = 2 * s.Precision * s.Recall / (s.Precision + s.Recall)
	} else {
		s.F1 = math.NaN()
	}
	s.StrictAccuracy = ratio(s.TP+s.TN, s.Answered+s.Invalid+s.Failed)

	s.TimedCalls = len(times)
	s.MeanMs, s.MedianMs, s.P95Ms, s.MinMs, s.MaxMs = stats(times)
	s.OllamaMeanMs, _, _, _, _ = stats(ollama)
	s.ImagePrepMeanMs, _, _, _, _ = stats(prep)

	for _, name := range order {
		s.ByCategory = append(s.ByCategory, *groups[name])
	}
	return s
}

func ratio(a, b int) float64 {
	if b == 0 {
		return math.NaN()
	}
	return float64(a) / float64(b)
}

// stats returns mean, median, 95th percentile (nearest rank), min, max.
func stats(xs []float64) (mean, median, p95, lo, hi float64) {
	if len(xs) == 0 {
		n := math.NaN()
		return n, n, n, n, n
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	var sum float64
	for _, x := range s {
		sum += x
	}
	rank := func(p float64) float64 {
		i := int(math.Ceil(p*float64(len(s)))) - 1
		return s[max(0, min(i, len(s)-1))]
	}
	if len(s)%2 == 1 {
		median = s[len(s)/2]
	} else {
		median = (s[len(s)/2-1] + s[len(s)/2]) / 2
	}
	return sum / float64(len(s)), median, rank(0.95), s[0], s[len(s)-1]
}

func pct(x float64) string {
	if math.IsNaN(x) {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", 100*x)
}

func dec(x float64) string {
	if math.IsNaN(x) {
		return "n/a"
	}
	return fmt.Sprintf("%.3f", x)
}

func secs(ms float64) string {
	if math.IsNaN(ms) {
		return "n/a"
	}
	return fmt.Sprintf("%.2f s", ms/1000)
}

// Text renders the summary for the terminal and the summary file.
func (s Summary) Text(model, positive string) string {
	negative := Match
	if positive == Match {
		negative = Mismatch
	}
	var b strings.Builder
	line := strings.Repeat("=", 66)
	fmt.Fprintf(&b, "%s\n IMAGE MATCHING ACCURACY  -  %s\n%s\n", line, model, line)

	fmt.Fprintf(&b, "Cases                     %d\n", s.Total)
	fmt.Fprintf(&b, "  Answered (scored)       %d\n", s.Answered)
	fmt.Fprintf(&b, "  Invalid model response  %d   (model replied, not the expected JSON)\n", s.Invalid)
	fmt.Fprintf(&b, "  Failed requests         %d   (Ollama error, timeout, unreachable)\n", s.Failed)
	fmt.Fprintf(&b, "  Image not loadable      %d   (model not asked; dataset problem)\n\n", s.ImageFailed)

	fmt.Fprintf(&b, "Positive class: %s\n\n", positive)
	fmt.Fprintf(&b, "                          Predicted %-9s Predicted %s\n", positive, negative)
	fmt.Fprintf(&b, "  Expected %-9s       TP = %-12d FN = %d\n", positive, s.TP, s.FN)
	fmt.Fprintf(&b, "  Expected %-9s       FP = %-12d TN = %d\n\n", negative, s.FP, s.TN)

	fmt.Fprintf(&b, "Accuracy                  %s   (%d of %d answered cases right)\n", pct(s.Accuracy), s.TP+s.TN, s.Answered)
	fmt.Fprintf(&b, "Precision                 %s\n", dec(s.Precision))
	fmt.Fprintf(&b, "Recall                    %s\n", dec(s.Recall))
	fmt.Fprintf(&b, "F1 score                  %s\n", dec(s.F1))
	fmt.Fprintf(&b, "Strict accuracy           %s   (invalid + failed counted as wrong)\n\n", pct(s.StrictAccuracy))

	fmt.Fprintf(&b, "Time per image (%d model calls, model load excluded by warm-up)\n", s.TimedCalls)
	fmt.Fprintf(&b, "  Average                 %s\n", secs(s.MeanMs))
	fmt.Fprintf(&b, "  Median                  %s\n", secs(s.MedianMs))
	fmt.Fprintf(&b, "  95th percentile         %s\n", secs(s.P95Ms))
	fmt.Fprintf(&b, "  Min / Max               %s / %s\n", secs(s.MinMs), secs(s.MaxMs))
	fmt.Fprintf(&b, "  Ollama-reported average %s\n", secs(s.OllamaMeanMs))
	fmt.Fprintf(&b, "  Image fetch + resize    %s (not included above)\n", secs(s.ImagePrepMeanMs))
	if s.Workers > 1 {
		fmt.Fprintf(&b, "  Note: %d workers ran at once, so each call above includes time spent\n", s.Workers)
		fmt.Fprintf(&b, "  waiting on the others. For single-image latency, run with -workers 1.\n")
	}
	if s.RunCases > 0 {
		fmt.Fprintf(&b, "\nThis run: %d cases in %s with %d worker(s) = %s per image (throughput)\n",
			s.RunCases, s.RunWall.Round(time.Second), s.Workers, secs(float64(s.RunWall.Milliseconds())/float64(s.RunCases)))
	}
	b.WriteString("\n")

	fmt.Fprintf(&b, "By category\n")
	fmt.Fprintf(&b, "  %-30s %-9s %5s %8s %8s %9s\n", "category", "expected", "cases", "answered", "correct", "accuracy")
	for _, g := range s.ByCategory {
		fmt.Fprintf(&b, "  %-30.30s %-9s %5d %8d %8d %9s\n", g.Name, g.Expected, g.Cases, g.Answered, g.Correct, pct(ratio(g.Correct, g.Answered)))
	}
	b.WriteString(line + "\n")
	return b.String()
}
