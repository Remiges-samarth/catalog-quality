package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
)

// recorder is a pass-through proxy in front of Ollama. The service's judge
// talks to it instead of to Ollama directly, so the evaluation can keep
// the model's raw answer and Ollama's own timings for the CSV report
// without changing the judge. Requests and replies are forwarded as is.
type recorder struct {
	srv  *httptest.Server
	mu   sync.Mutex
	last call
}

// call is what the recorder saw of the last /api/chat request.
type call struct {
	Seen    bool
	Status  int
	Content string // message.content: the model's raw answer
	Err     string // Ollama's error field, or a proxy/transport error
	TotalMs int64  // Ollama total_duration
	LoadMs  int64  // Ollama load_duration (model loading)
}

// Answered reports whether Ollama returned a model answer.
func (c call) Answered() bool {
	return c.Seen && c.Status == http.StatusOK && c.Err == "" && strings.TrimSpace(c.Content) != ""
}

// HasMatchField reports whether the raw answer is a JSON object carrying a
// boolean imageMatchesProduct. The judge's parser would silently read a
// missing field as false (MISMATCH); this keeps such answers out of the
// accuracy numbers and counts them as invalid instead.
func (c call) HasMatchField() bool {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(c.Content), &m) != nil {
		return false
	}
	v := strings.TrimSpace(string(m["imageMatchesProduct"]))
	return v == "true" || v == "false"
}

func newRecorder(target string) (*recorder, error) {
	u, err := url.Parse(strings.TrimRight(target, "/"))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad Ollama URL %q", target)
	}
	r := &recorder{}
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.URL.Path != "/api/chat" {
			return nil
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(body))
		var out struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Error         string `json:"error"`
			TotalDuration int64  `json:"total_duration"`
			LoadDuration  int64  `json:"load_duration"`
		}
		c := call{Seen: true, Status: resp.StatusCode}
		if err != nil {
			c.Err = "reading reply: " + err.Error()
		} else if jerr := json.Unmarshal(body, &out); jerr != nil {
			c.Err = "reply is not JSON: " + strings.TrimSpace(string(body))
		} else {
			c.Content, c.Err = out.Message.Content, out.Error
			c.TotalMs, c.LoadMs = out.TotalDuration/1e6, out.LoadDuration/1e6
		}
		r.set(c)
		return nil
	}
	proxy.ErrorHandler = func(w http.ResponseWriter, req *http.Request, err error) {
		if req.URL.Path == "/api/chat" {
			r.set(call{Seen: true, Status: http.StatusBadGateway, Err: err.Error()})
		}
		w.WriteHeader(http.StatusBadGateway)
	}
	r.srv = httptest.NewServer(proxy)
	return r, nil
}

func (r *recorder) URL() string { return r.srv.URL }
func (r *recorder) Close()      { r.srv.Close() }

func (r *recorder) set(c call) {
	r.mu.Lock()
	r.last = c
	r.mu.Unlock()
}

func (r *recorder) Reset() { r.set(call{}) }

func (r *recorder) Last() call {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}
