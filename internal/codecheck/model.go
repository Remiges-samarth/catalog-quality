package codecheck

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/ion/winroom/catalog-quality/internal/judge"
)

// Normal is the label of genuine product text. Every other label names a
// kind of code (javascript, sql, base64, ...).
const Normal = "normal"

// Model is a trained classifier plus the thresholds that turn its score
// into a decision.
type Model struct {
	// Version identifies the trained model in reports.
	Version  string `json:"version"`
	NGramMin int    `json:"ngramMin"`
	NGramMax int    `json:"ngramMax"`
	// Vocab maps an n-gram to its feature index; IDF is indexed the same.
	Vocab map[string]int `json:"vocab"`
	IDF   []float64      `json:"idf"`
	// Labels are the classes; W[k] and B[k] are the weights and bias of
	// Labels[k].
	Labels []string    `json:"labels"`
	W      [][]float64 `json:"w"`
	B      []float64   `json:"b"`
	// Score is P(not normal). Score >= Fail is reported as the predicted
	// code class; Review <= Score < Fail as SUSPICIOUS (needs a person);
	// below Review as NORMAL.
	Review float64 `json:"review"`
	Fail   float64 `json:"fail"`
	// Kinds maps each label to the service's classification and the type
	// named in the finding.
	Kinds map[string]Kind `json:"kinds"`
	// Trained records what the model was trained and tuned on.
	Trained map[string]any `json:"trained,omitempty"`
}

// Kind is how a label is reported.
type Kind struct {
	Classification string `json:"classification"`
	Type           string `json:"type"`
}

//go:embed model.json
var embedded []byte

// Load returns the model built into the binary.
func Load() (*Model, error) {
	return Parse(embedded)
}

// Parse reads a model written by eval/codecheck/train.
func Parse(data []byte) (*Model, error) {
	var m Model
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("codecheck model: %w", err)
	}
	if len(m.Labels) == 0 || len(m.W) != len(m.Labels) || len(m.B) != len(m.Labels) || len(m.IDF) != len(m.Vocab) {
		return nil, fmt.Errorf("codecheck model %q: inconsistent shape", m.Version)
	}
	if !(m.Review > 0 && m.Review <= m.Fail && m.Fail <= 1) {
		return nil, fmt.Errorf("codecheck model %q: thresholds must satisfy 0 < review <= fail <= 1, got %v and %v", m.Version, m.Review, m.Fail)
	}
	if m.index(Normal) < 0 {
		return nil, fmt.Errorf("codecheck model %q: no %q label", m.Version, Normal)
	}
	return &m, nil
}

func (m *Model) index(label string) int {
	for k, l := range m.Labels {
		if l == label {
			return k
		}
	}
	return -1
}

// Probabilities returns P(label | text) for every label, in Labels order.
func (m *Model) Probabilities(text string) []float64 {
	return m.softmax(m.logits(m.vectorize(text)))
}

func (m *Model) logits(x []feature) []float64 {
	z := make([]float64, len(m.Labels))
	for k := range m.Labels {
		z[k] = m.B[k]
		for _, f := range x {
			z[k] += m.W[k][f.j] * f.v
		}
	}
	return z
}

func (m *Model) softmax(z []float64) []float64 {
	top := math.Inf(-1)
	for _, v := range z {
		top = math.Max(top, v)
	}
	p := make([]float64, len(z))
	var sum float64
	for k, v := range z {
		p[k] = math.Exp(v - top)
		sum += p[k]
	}
	for k := range p {
		p[k] /= sum
	}
	return p
}

// Score is the probability that text is not normal product text.
func (m *Model) Score(text string) float64 {
	return 1 - m.Probabilities(text)[m.index(Normal)]
}

// Text is what the model reads for one product: the name and the
// description, as the check covers.
func Text(name, description string) string {
	return strings.TrimSpace(name + "\n" + description)
}

// Classify answers the code check for one product, in the same shape the
// generative judge answers it, so the existing rule reports it.
func (m *Model) Classify(name, description string) judge.CodeCheck {
	text := Text(name, description)
	x := m.vectorize(text)
	z := m.logits(x)
	p := m.softmax(z)
	normal := m.index(Normal)
	score := 1 - p[normal]

	// The most likely kind of code, whatever the decision.
	best := -1
	for k := range p {
		if k != normal && (best < 0 || p[k] > p[best]) {
			best = k
		}
	}
	kind := m.Kinds[m.Labels[best]]
	evidence := m.evidence(x, best, normal)

	switch {
	case score >= m.Fail:
		return judge.CodeCheck{
			Classification: kind.Classification, DetectedType: kind.Type, Severity: "HIGH",
			Confidence: round(score),
			Reason: fmt.Sprintf("Decision model %s: %.0f%% likely code or script (fail threshold %.0f%%), most like %s.",
				m.Version, 100*score, 100*m.Fail, kind.Type),
			Evidence: evidence,
		}
	case score >= m.Review:
		return judge.CodeCheck{
			Classification: judge.CodeSuspicious, DetectedType: kind.Type, Severity: "MEDIUM",
			Confidence: round(score),
			Reason: fmt.Sprintf("Decision model %s: %.0f%% likely code or script, between the review (%.0f%%) and fail (%.0f%%) thresholds; needs a person to check. Most like %s.",
				m.Version, 100*score, 100*m.Review, 100*m.Fail, kind.Type),
			Evidence: evidence,
		}
	default:
		return judge.CodeCheck{
			Classification: judge.CodeNormal, DetectedType: "None", Severity: "LOW",
			Confidence: round(1 - score),
			Reason:     fmt.Sprintf("Decision model %s: %.0f%% likely code or script, below the review threshold (%.0f%%).", m.Version, 100*score, 100*m.Review),
			Evidence:   []string{},
		}
	}
}

// evidence names the n-grams in the text that pushed it most towards the
// predicted code class rather than normal text.
func (m *Model) evidence(x []feature, class, normal int) []string {
	type contrib struct {
		j int
		v float64
	}
	var cs []contrib
	for _, f := range x {
		if c := f.v * (m.W[class][f.j] - m.W[normal][f.j]); c > 0 {
			cs = append(cs, contrib{f.j, c})
		}
	}
	sort.Slice(cs, func(a, b int) bool {
		if cs[a].v != cs[b].v {
			return cs[a].v > cs[b].v
		}
		return cs[a].j < cs[b].j
	})
	names := make([]string, len(m.Vocab))
	for g, j := range m.Vocab {
		names[j] = g
	}
	out := []string{}
	for _, c := range cs {
		if len(out) == 5 {
			break
		}
		g := strings.TrimSpace(names[c.j])
		if len([]rune(g)) >= 3 {
			out = append(out, g)
		}
	}
	return out
}

func round(v float64) float64 { return math.Round(v*1000) / 1000 }
