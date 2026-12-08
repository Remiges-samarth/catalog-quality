package judge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const vllmAnswer = `{"imageMatchesProduct": false, "imageReason": "The image shows an iPhone.",
	"contradictions": [{"property": "storage", "specifications": "64GB", "description": "128GB"}], "legalConcern": "",
	"codeCheck": {"classification": "NORMAL", "detectedType": "None", "severity": "LOW", "confidence": 0.95, "reason": "Ordinary phone listing.", "evidence": []}}`

func chatResponse(content, finish string) map[string]any {
	return map[string]any{
		"model":   "Qwen/Qwen2.5-VL-3B-Instruct",
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "finish_reason": finish}},
		"usage":   map[string]any{"prompt_tokens": 900, "completion_tokens": 120},
	}
}

func TestVLLMJudge(t *testing.T) {
	var got map[string]any
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		auth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(chatResponse(vllmAnswer, "stop"))
	}))
	defer srv.Close()

	v := NewVLLM(srv.URL+"/v1/", "Qwen/Qwen2.5-VL-3B-Instruct", "Indonesia", "secret", 0, 2, 5*time.Second)
	verdicts, errs := v.Judge(context.Background(), []Product{
		{Key: "s24", Name: "Samsung Galaxy S24", Description: "128GB storage", Specifications: "Storage: 64GB", Image: []byte{0xff, 0xd8}},
	})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	vd := verdicts["s24"]
	if !vd.ImageChecked || vd.ImageMatchesProduct || len(vd.Contradictions) != 1 || vd.CodeCheck.Classification != CodeNormal ||
		vd.Model != "vllm/Qwen/Qwen2.5-VL-3B-Instruct" {
		t.Errorf("verdict %+v", vd)
	}
	if auth != "Bearer secret" {
		t.Errorf("Authorization %q", auth)
	}
	// The request: system prompt, then the user message as an image part
	// followed by the listing text, with the answer constrained to the
	// verdict schema.
	msgs, _ := got["messages"].([]any)
	if got["model"] != "Qwen/Qwen2.5-VL-3B-Instruct" || got["temperature"] != 0.0 || got["max_tokens"] != 1024.0 || len(msgs) != 2 {
		t.Fatalf("request %v", got)
	}
	sys, _ := msgs[0].(map[string]any)
	if sys["role"] != "system" || !strings.Contains(sys["content"].(string), "codeCheck") {
		t.Errorf("system message %v", sys)
	}
	parts, _ := msgs[1].(map[string]any)["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("user parts %v", parts)
	}
	img, _ := parts[0].(map[string]any)
	txt, _ := parts[1].(map[string]any)
	if img["type"] != "image_url" || img["image_url"].(map[string]any)["url"] != "data:image/jpeg;base64,/9g=" {
		t.Errorf("image part %v", img)
	}
	if txt["type"] != "text" || !strings.Contains(txt["text"].(string), "<name>Samsung Galaxy S24</name>") {
		t.Errorf("text part %v", txt)
	}
	rf, _ := got["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["schema"] == nil {
		t.Errorf("response_format %v", rf)
	}
}

func TestVLLMJudgeTextOnly(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(chatResponse(vllmAnswer, "stop"))
	}))
	defer srv.Close()
	verdicts, errs := NewVLLM(srv.URL+"/v1", "m", "ID", "", 512, 1, 5*time.Second).Judge(context.Background(), []Product{{Key: "x", Name: "X"}})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if v := verdicts["x"]; v.ImageChecked || !v.ImageMatchesProduct {
		t.Errorf("no image: verdict %+v", v)
	}
	parts := got["messages"].([]any)[1].(map[string]any)["content"].([]any)
	if len(parts) != 1 || parts[0].(map[string]any)["type"] != "text" || got["max_tokens"] != 512.0 {
		t.Errorf("request %v", got)
	}
}

func TestVLLMJudgeErrors(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		want    string
	}{
		{"vllm error body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"object":"error","message":"The model ` + "`qwen`" + ` does not exist.","type":"NotFoundError","code":404}`))
		}, "does not exist"},
		{"openai error body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"max_tokens is too large","type":"invalid_request_error"}}`))
		}, "max_tokens is too large"},
		{"plain text error", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
		}, "upstream down"},
		{"cut off", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(chatResponse(`{"imageMatchesProduct": tr`, "length"))
		}, "cut off at max_tokens"},
		{"no choices", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"model":"m","choices":[]}`))
		}, "no choices"},
		{"answer not json", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(chatResponse("I think it is fine.", "stop"))
		}, "not the expected JSON"},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, "Client.Timeout"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(c.handler)
			defer srv.Close()
			verdicts, errs := NewVLLM(srv.URL+"/v1", "m", "ID", "", 0, 1, 100*time.Millisecond).Judge(context.Background(), []Product{{Key: "x", Name: "X"}})
			if len(verdicts) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), c.want) {
				t.Errorf("verdicts %v errs %v, want error containing %q", verdicts, errs, c.want)
			}
		})
	}
}

func TestVLLMReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"Qwen/Qwen2.5-VL-3B-Instruct","object":"model"}]}`))
	}))
	defer srv.Close()

	if err := NewVLLM(srv.URL+"/v1", "Qwen/Qwen2.5-VL-3B-Instruct", "ID", "", 0, 1, time.Second).Ready(context.Background()); err != nil {
		t.Errorf("served model: %v", err)
	}
	err := NewVLLM(srv.URL+"/v1", "Qwen/Qwen2.5-VL-7B-Instruct", "ID", "", 0, 1, time.Second).Ready(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not served") {
		t.Errorf("missing model: got %v", err)
	}
	srv.Close()
	if err := NewVLLM(srv.URL+"/v1", "m", "ID", "", 0, 1, time.Second).Ready(context.Background()); err == nil {
		t.Error("server down: want an error")
	}
}
