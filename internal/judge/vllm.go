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

// VLLM judges products with a vision model served by vLLM, through its
// OpenAI-compatible chat completions API. It asks the same questions as
// the other judges and constrains the answer to the same JSON schema, with
// vLLM's structured outputs (response_format json_schema).
type VLLM struct {
	baseURL     string // ends in /v1
	model       string
	market      string
	apiKey      string
	maxTokens   int
	concurrency int
	client      *http.Client
}

// NewVLLM builds a judge for the vLLM server at baseURL (for example
// http://vllm:8000/v1). model is the served model name, as listed by
// GET /v1/models. apiKey is sent as a bearer token when not empty (vLLM's
// --api-key). timeout bounds one product's request.
func NewVLLM(baseURL, model, market, apiKey string, maxTokens, concurrency int, timeout time.Duration) *VLLM {
	if maxTokens < 1 {
		maxTokens = 1024
	}
	return &VLLM{
		baseURL:     strings.TrimRight(baseURL, "/"),
		model:       model,
		market:      market,
		apiKey:      apiKey,
		maxTokens:   maxTokens,
		concurrency: concurrency,
		client:      &http.Client{Timeout: timeout},
	}
}

// Judge asks about each product, at most concurrency at a time. vLLM
// batches concurrent requests, so a higher concurrency than Ollama's
// pays off on a GPU.
func (v *VLLM) Judge(ctx context.Context, products []Product) (map[string]Verdict, []error) {
	return judgeAll(ctx, products, v.concurrency, v.judgeOne)
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAIMessage struct {
	Role string `json:"role"`
	// Content is a string for the system message and a list of parts
	// (image, then text) for the user message.
	Content any `json:"content"`
}

type openAIChatRequest struct {
	Model          string          `json:"model"`
	Messages       []openAIMessage `json:"messages"`
	Temperature    float64         `json:"temperature"`
	Seed           int             `json:"seed"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat map[string]any  `json:"response_format"`
}

type openAIChatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// apiError reads the error message from an error response: vLLM answers
// {"object":"error","message":...}, OpenAI-style servers answer
// {"error":{"message":...}}.
func apiError(raw []byte) string {
	var e struct {
		Message string          `json:"message"`
		Error   json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil {
		if e.Message != "" {
			return e.Message
		}
		var nested struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Error, &nested) == nil && nested.Message != "" {
			return nested.Message
		}
		var s string
		if json.Unmarshal(e.Error, &s) == nil && s != "" {
			return s
		}
	}
	return truncate(strings.TrimSpace(string(raw)), 300)
}

func (v *VLLM) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, v.baseURL+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if v.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+v.apiKey)
	}
	return v.client.Do(req)
}

// Ready reports whether the vLLM server answers and serves the model.
func (v *VLLM) Ready(ctx context.Context) error {
	resp, err := v.do(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return fmt.Errorf("vllm server not reachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("reading model list: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("vllm server answered %s: %s", resp.Status, apiError(raw))
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return fmt.Errorf("reading model list: %w", err)
	}
	var ids []string
	for _, m := range list.Data {
		if m.ID == v.model {
			return nil
		}
		ids = append(ids, m.ID)
	}
	return fmt.Errorf("model %q is not served (served models: %v)", v.model, ids)
}

func (v *VLLM) judgeOne(ctx context.Context, p Product) (Verdict, error) {
	var parts []openAIContentPart
	if len(p.Image) > 0 {
		parts = append(parts, openAIContentPart{Type: "image_url", ImageURL: &openAIImageURL{
			URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(p.Image),
		}})
	}
	text := listingText(p) + "\n\nAnswer with the JSON object only."
	parts = append(parts, openAIContentPart{Type: "text", Text: text})
	body, err := json.Marshal(openAIChatRequest{
		Model: v.model,
		Messages: []openAIMessage{
			{Role: "system", Content: systemPrompt(v.market)},
			{Role: "user", Content: parts},
		},
		// Temperature 0 so the same product gets the same answer.
		Temperature: 0,
		Seed:        1,
		MaxTokens:   v.maxTokens,
		ResponseFormat: map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "verdict",
				"schema": verdictSchema,
				"strict": true,
			},
		},
	})
	if err != nil {
		return Verdict{}, err
	}
	logger := logctx.From(ctx)
	logger.Debug0().LogActivity("vllm request sent", map[string]any{
		"product": p.Key, "model": v.model, "url": v.baseURL + "/chat/completions",
		"imageBytes": len(p.Image), "textChars": len(text), "requestBytes": len(body),
	})
	start := time.Now()
	resp, err := v.do(ctx, http.MethodPost, "/chat/completions", body)
	if err != nil {
		return Verdict{}, fmt.Errorf("vllm request failed (is the vllm server running at %s?): %w", v.baseURL, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return Verdict{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return Verdict{}, fmt.Errorf("vllm: %s: %s", resp.Status, apiError(raw))
	}
	var out openAIChatResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return Verdict{}, fmt.Errorf("vllm: unreadable answer: %w (answer: %q)", err, truncate(string(raw), 300))
	}
	if len(out.Choices) == 0 {
		return Verdict{}, fmt.Errorf("vllm: answer has no choices")
	}
	choice := out.Choices[0]
	logger.Debug0().LogActivity("vllm answered", map[string]any{
		"product": p.Key, "model": out.Model, "totalMs": time.Since(start).Milliseconds(),
		"promptTokens": out.Usage.PromptTokens, "answerTokens": out.Usage.CompletionTokens,
		"finishReason": choice.FinishReason, "answer": truncate(choice.Message.Content, 2000),
	})
	if choice.FinishReason == "length" {
		return Verdict{}, fmt.Errorf("vllm: answer cut off at max_tokens (%d)", v.maxTokens)
	}
	return parseVerdict(choice.Message.Content, p, "vllm/"+out.Model)
}
