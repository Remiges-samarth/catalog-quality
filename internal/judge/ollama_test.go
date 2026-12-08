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

func TestOllamaJudge(t *testing.T) {
	var got ollamaChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		answer := `{"imageMatchesProduct": false, "imageReason": "The image shows an iPhone.",
			"contradictions": [{"property": "storage", "specifications": "64GB", "description": "128GB"}], "legalConcern": "",
			"codeCheck": {"classification": "NORMAL", "detectedType": "None", "severity": "LOW", "confidence": 0.95, "reason": "Ordinary phone listing.", "evidence": []}}`
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "qwen2.5vl:3b", "message": map[string]any{"role": "assistant", "content": answer}})
	}))
	defer srv.Close()

	o := NewOllama(srv.URL, "qwen2.5vl:3b", "Indonesia", 2, 5*time.Second)
	verdicts, errs := o.Judge(context.Background(), []Product{
		{Key: "s24", Name: "Samsung Galaxy S24", Description: "128GB storage", Specifications: "Storage: 64GB", Image: []byte{0xff, 0xd8}},
	})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	v := verdicts["s24"]
	if !v.ImageChecked || v.ImageMatchesProduct || len(v.Contradictions) != 1 || v.CodeCheck.Classification != CodeNormal || v.Model != "ollama/qwen2.5vl:3b" {
		t.Errorf("verdict %+v", v)
	}
	if got.Model != "qwen2.5vl:3b" || got.Stream || got.Format == nil || len(got.Messages) != 2 ||
		len(got.Messages[1].Images) != 1 || !strings.Contains(got.Messages[1].Content, "<name>Samsung Galaxy S24</name>") {
		t.Errorf("request %+v", got)
	}
}

func TestOllamaJudgeReportsServerError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error": "model \"qwen2.5vl:3b\" not found, try pulling it first"}`))
	}))
	defer srv.Close()
	verdicts, errs := NewOllama(srv.URL, "qwen2.5vl:3b", "Indonesia", 1, 5*time.Second).Judge(context.Background(), []Product{{Key: "x", Name: "X"}})
	if len(verdicts) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "try pulling it first") {
		t.Errorf("verdicts %v errs %v", verdicts, errs)
	}
}

func TestOllamaReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5vl:3b"},{"name":"llava:latest"}]}`))
	}))
	defer srv.Close()

	if err := NewOllama(srv.URL, "qwen2.5vl:3b", "ID", 1, time.Second).Ready(context.Background()); err != nil {
		t.Errorf("pulled model: %v", err)
	}
	if err := NewOllama(srv.URL, "llava", "ID", 1, time.Second).Ready(context.Background()); err != nil {
		t.Errorf("model pulled as :latest: %v", err)
	}
	err := NewOllama(srv.URL, "qwen2.5vl:7b", "ID", 1, time.Second).Ready(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not pulled") {
		t.Errorf("missing model: got %v", err)
	}
	srv.Close()
	if err := NewOllama(srv.URL, "qwen2.5vl:3b", "ID", 1, time.Second).Ready(context.Background()); err == nil {
		t.Error("server down: want an error")
	}
}

func TestOllamaWithoutCodeCheck(t *testing.T) {
	var got ollamaChatRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		answer := `{"imageMatchesProduct": true, "imageReason": "no image", "contradictions": [], "legalConcern": ""}`
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "qwen2.5vl:3b", "message": map[string]any{"role": "assistant", "content": answer}})
	}))
	defer srv.Close()

	o := NewOllama(srv.URL, "qwen2.5vl:3b", "Indonesia", 1, 5*time.Second).WithoutCodeCheck()
	verdicts, errs := o.Judge(context.Background(), []Product{{Key: "k", Name: "Kopi"}})
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if c := verdicts["k"].CodeCheck; c.Classification != "" {
		t.Errorf("code check %+v, want empty: the question was not asked", c)
	}
	if strings.Contains(got.Messages[0].Content, "codeCheck") {
		t.Error("the prompt still asks the code question")
	}
	props := got.Format["properties"].(map[string]any)
	if _, ok := props["codeCheck"]; ok {
		t.Error("the answer schema still has codeCheck")
	}
	for _, r := range got.Format["required"].([]any) {
		if r == "codeCheck" {
			t.Error("codeCheck still required")
		}
	}
	// The shared schema and prompt the other providers use are unchanged.
	if _, ok := verdictSchema["properties"].(map[string]any)["codeCheck"]; !ok || !strings.Contains(systemPrompt("ID"), "codeCheck") {
		t.Error("the default prompt and schema must still ask the code question")
	}
}
