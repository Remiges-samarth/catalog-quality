package codecheck

import (
	"math"
	"sort"
)

// Example is one labelled text.
type Example struct {
	Text  string
	Label string
}

// TrainOptions are the model's hyperparameters.
type TrainOptions struct {
	NGramMin, NGramMax int
	// MinDF drops n-grams seen in fewer training texts.
	MinDF int
	// MaxFeatures keeps the n-grams seen in the most training texts.
	MaxFeatures int
	// L2 is the weight penalty; Epochs and LearningRate drive gradient
	// descent (Adam).
	L2           float64
	Epochs       int
	LearningRate float64
}

// Train fits the vocabulary, IDF and weights on train only, so nothing
// about validation or test data leaks into the model. Thresholds and
// kinds are left for the caller to set.
func Train(train []Example, labels []string, o TrainOptions) *Model {
	m := &Model{NGramMin: o.NGramMin, NGramMax: o.NGramMax, Labels: labels}

	// Vocabulary: document frequency over the training texts.
	df := map[string]int{}
	grams := make([]map[string]int, len(train))
	for i, ex := range train {
		grams[i] = ngrams(ex.Text, o.NGramMin, o.NGramMax)
		for g := range grams[i] {
			df[g]++
		}
	}
	var keep []string
	for g, c := range df {
		if c >= o.MinDF {
			keep = append(keep, g)
		}
	}
	sort.Slice(keep, func(a, b int) bool {
		if df[keep[a]] != df[keep[b]] {
			return df[keep[a]] > df[keep[b]]
		}
		return keep[a] < keep[b]
	})
	if o.MaxFeatures > 0 && len(keep) > o.MaxFeatures {
		keep = keep[:o.MaxFeatures]
	}
	sort.Strings(keep)
	m.Vocab = make(map[string]int, len(keep))
	m.IDF = make([]float64, len(keep))
	n := float64(len(train))
	for j, g := range keep {
		m.Vocab[g] = j
		m.IDF[j] = math.Log((1+n)/(1+float64(df[g]))) + 1 // smoothed IDF
	}

	xs := make([][]feature, len(train))
	ys := make([]int, len(train))
	for i, ex := range train {
		xs[i] = m.vectorize(ex.Text)
		ys[i] = indexOf(labels, ex.Label)
	}

	// Multinomial logistic regression, full-batch Adam with L2. The loss is
	// convex, so a fixed number of epochs reaches the same optimum.
	K, D := len(labels), len(keep)
	m.W = make([][]float64, K)
	m.B = make([]float64, K)
	mw, vw := make([][]float64, K), make([][]float64, K)
	for k := range m.W {
		m.W[k], mw[k], vw[k] = make([]float64, D), make([]float64, D), make([]float64, D)
	}
	mb, vb := make([]float64, K), make([]float64, K)
	const b1, b2, eps = 0.9, 0.999, 1e-8
	gw := make([][]float64, K)
	for k := range gw {
		gw[k] = make([]float64, D)
	}
	gb := make([]float64, K)
	for t := 1; t <= o.Epochs; t++ {
		for k := range gw {
			for j := range gw[k] {
				gw[k][j] = o.L2 * m.W[k][j]
			}
			gb[k] = 0
		}
		for i, x := range xs {
			p := m.softmax(m.logits(x))
			for k := range p {
				d := p[k]
				if k == ys[i] {
					d--
				}
				d /= n
				gb[k] += d
				for _, f := range x {
					gw[k][f.j] += d * f.v
				}
			}
		}
		c1, c2 := 1-math.Pow(b1, float64(t)), 1-math.Pow(b2, float64(t))
		for k := range m.W {
			for j := range m.W[k] {
				g := gw[k][j]
				mw[k][j] = b1*mw[k][j] + (1-b1)*g
				vw[k][j] = b2*vw[k][j] + (1-b2)*g*g
				m.W[k][j] -= o.LearningRate * (mw[k][j] / c1) / (math.Sqrt(vw[k][j]/c2) + eps)
			}
			mb[k] = b1*mb[k] + (1-b1)*gb[k]
			vb[k] = b2*vb[k] + (1-b2)*gb[k]*gb[k]
			m.B[k] -= o.LearningRate * (mb[k] / c1) / (math.Sqrt(vb[k]/c2) + eps)
		}
	}
	return m
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	panic("codecheck: unknown label " + s)
}
