// Package codecheck is a decision model for the code-or-script check: a
// multinomial logistic regression over character n-grams (TF-IDF) that
// answers whether a product's name and description hold programming code,
// a script, an injection payload or encoded code instead of product
// information.
//
// Unlike the generative judge it returns a probability, not generated
// text. Two thresholds, chosen on validation data, turn that probability
// into a decision: NORMAL (pass), SUSPICIOUS (review) or the predicted
// code class (fail). The model is trained by eval/codecheck/train and
// embedded in the binary (model.json), so it needs no model server.
package codecheck

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// normalize lowercases s and collapses every run of whitespace into one
// space, so "<SCRIPT>\n\n alert" and "<script> alert" give the same
// n-grams.
func normalize(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsSpace(r) {
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	return b.String()
}

// ngrams counts the character n-grams of the normalized text, for every
// n from lo to hi, over Unicode code points.
func ngrams(s string, lo, hi int) map[string]int {
	r := []rune(" " + normalize(s) + " ")
	out := map[string]int{}
	for n := lo; n <= hi; n++ {
		for i := 0; i+n <= len(r); i++ {
			out[string(r[i:i+n])]++
		}
	}
	return out
}

// feature is one non-zero entry of a sparse vector.
type feature struct {
	j int
	v float64
}

// vectorize turns text into the model's sparse TF-IDF vector: sublinear
// term frequency (1 + ln count) times IDF, L2-normalized. N-grams not in
// the vocabulary are ignored. Entries are sorted by index so every sum
// over them is done in the same order, which keeps training and scoring
// exactly reproducible.
func (m *Model) vectorize(text string) []feature {
	var x []feature
	for g, c := range ngrams(text, m.NGramMin, m.NGramMax) {
		if j, ok := m.Vocab[g]; ok {
			x = append(x, feature{j, (1 + math.Log(float64(c))) * m.IDF[j]})
		}
	}
	sort.Slice(x, func(a, b int) bool { return x[a].j < x[b].j })
	var norm float64
	for _, f := range x {
		norm += f.v * f.v
	}
	if norm > 0 {
		norm = math.Sqrt(norm)
		for i := range x {
			x[i].v /= norm
		}
	}
	return x
}
