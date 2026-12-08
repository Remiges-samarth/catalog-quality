package judge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ion/winroom/catalog-quality/internal/logctx"
)

// Ollama judges products with an open vision model served by a local
// Ollama server, so no API key is needed and nothing leaves the network.
// Small local models are less reliable than Claude; their verdicts are
// advisory like every other.
type Ollama struct {
	baseURL     string
	model       string
	market      string
	concurrency int
	client      *http.Client
	// noCode leaves the code-or-script question out of the prompt, for
	// when another component answers it (CODE_CHECK_PROVIDER=decision).
	noCode bool
}

// NewOllama builds a judge for the Ollama server at baseURL (for example
// http://ollama:11434). timeout bounds one product's request; on a CPU a
// 3B vision model takes tens of seconds per product.
func NewOllama(baseURL, model, market string, concurrency int, timeout time.Duration) *Ollama {
	return &Ollama{
		baseURL:     strings.TrimRight(baseURL, "/"),
		model:       model,
		market:      market,
		concurrency: concurrency,
		client:      &http.Client{Timeout: timeout},
	}
}

// WithoutCodeCheck stops asking the model the code-or-script question.
// The model then answers only the image, contradiction and legality
// questions, which makes each product faster.
func (o *Ollama) WithoutCodeCheck() *Ollama {
	o.noCode = true
	return o
}

// Judge asks about each product, at most concurrency at a time.
func (o *Ollama) Judge(ctx context.Context, products []Product) (map[string]Verdict, []error) {
	return judgeAll(ctx, products, o.concurrency, o.judgeOne)
}

type ollamaMessage struct {
	Role    string   `json:"role"`
	Content string   `json:"content"`
	Images  []string `json:"images,omitempty"`
}

type ollamaChatRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Stream   bool            `json:"stream"`
	// Format constrains the answer to the verdict's JSON schema.
	Format  map[string]any `json:"format"`
	Options map[string]any `json:"options"`
}

type ollamaChatResponse struct {
	Model   string        `json:"model"`
	Message ollamaMessage `json:"message"`
	Error   string        `json:"error"`
	// Timings Ollama reports, in nanoseconds. A large load duration means
	// the model was loaded into memory for this request.
	TotalDuration      int64 `json:"total_duration"`
	LoadDuration       int64 `json:"load_duration"`
	PromptEvalCount    int   `json:"prompt_eval_count"`
	PromptEvalDuration int64 `json:"prompt_eval_duration"`
	EvalCount          int   `json:"eval_count"`
	EvalDuration       int64 `json:"eval_duration"`
}

// Ready reports whether the Ollama server answers and has the model
// pulled.
func (o *Ollama) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.baseURL+"/api/tags", nil)
	if err != nil {
		return err
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return fmt.Errorf("ollama server not reachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama server answered %s", resp.Status)
	}
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tags); err != nil {
		return fmt.Errorf("reading model list: %w", err)
	}
	var names []string
	for _, m := range tags.Models {
		if m.Name == o.model || m.Name == o.model+":latest" {
			return nil
		}
		names = append(names, m.Name)
	}
	return fmt.Errorf("model %q is not pulled (pulled models: %v)", o.model, names)
}

func (o *Ollama) judgeOne(ctx context.Context, p Product) (Verdict, error) {
	user := ollamaMessage{Role: "user", Content: listingText(p) + "\n\nAnswer with the JSON object only."}
	if len(p.Image) > 0 {
		user.Images = []string{base64.StdEncoding.EncodeToString(p.Image)}
	}
	body, err := json.Marshal(ollamaChatRequest{
		Model:    o.model,
		Messages: []ollamaMessage{{Role: "system", Content: promptFor(o.market, !o.noCode)}, user},
		Stream:   false,
		Format:   schemaFor(!o.noCode),
		// Temperature 0 so the same product gets the same answer.
		Options: map[string]any{"temperature": 0, "seed": 1},
	})
	if err != nil {
		return Verdict{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return Verdict{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	logger := logctx.From(ctx)
	logger.Debug0().LogActivity("ollama request sent", map[string]any{
		"product": p.Key, "model": o.model, "url": o.baseURL + "/api/chat",
		"imageBytes": len(p.Image), "textChars": len(user.Content), "requestBytes": len(body),
	})
	resp, err := o.client.Do(req)
	if err != nil {
		return Verdict{}, fmt.Errorf("ollama request failed (is the ollama container running at %s?): %w", o.baseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Verdict{}, err
	}
	var out ollamaChatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Verdict{}, fmt.Errorf("ollama: %s: %s", resp.Status, strings.TrimSpace(string(raw)))
	}
	if resp.StatusCode != http.StatusOK || out.Error != "" {
		return Verdict{}, fmt.Errorf("ollama: %s: %s", resp.Status, out.Error)
	}
	logger.Debug0().LogActivity("ollama answered", map[string]any{
		"product":      p.Key,
		"model":        out.Model,
		"totalMs":      out.TotalDuration / 1e6,
		"loadMs":       out.LoadDuration / 1e6,
		"promptTokens": out.PromptEvalCount,
		"promptMs":     out.PromptEvalDuration / 1e6,
		"answerTokens": out.EvalCount,
		"answerMs":     out.EvalDuration / 1e6,
		"answer":       truncate(out.Message.Content, 2000),
	})
	v, err := parseVerdict(out.Message.Content, p, "ollama/"+out.Model)
	if err == nil && o.noCode {
		// Not asked: leave it empty rather than a NORMAL nobody gave.
		v.CodeCheck = CodeCheck{}
	}
	return v, err
}
