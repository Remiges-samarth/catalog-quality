package enrich

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ion/winroom/catalog-quality/internal/judge"
	"github.com/ion/winroom/catalog-quality/internal/media"
)

func testJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if (x/8+y/8)%2 == 0 {
				img.SetGray(x, y, color.Gray{Y: 230})
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestRunGathersInParallel checks that the AI judges a product as soon as
// its own image is downloaded, while another product's image is still
// downloading, and that the image, code and AI facts are all gathered.
// The slow image is held back until the AI has judged the fast product:
// a flow that waited for every image before judging would never release
// it, and the slow download would give up after its own time limit.
func TestRunGathersInParallel(t *testing.T) {
	pic := testJPEG(t)
	judgedFast := make(chan struct{})
	var once sync.Once
	var mu sync.Mutex
	slowBeforeJudge := false

	images := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow.jpg" {
			select {
			case <-judgedFast:
			case <-time.After(3 * time.Second):
				mu.Lock()
				slowBeforeJudge = true
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(pic)
	}))
	defer images.Close()

	var withImage []string
	ollama := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string   `json:"content"`
				Images  []string `json:"images"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := req.Messages[len(req.Messages)-1]
		mu.Lock()
		if len(user.Images) == 1 {
			withImage = append(withImage, user.Content)
		}
		mu.Unlock()
		if strings.Contains(user.Content, "<name>fast</name>") {
			once.Do(func() { close(judgedFast) })
		}
		answer := `{"imageMatchesProduct": true, "imageReason": "a pattern", "contradictions": [], "legalConcern": ""}`
		_ = json.NewEncoder(w).Encode(map[string]any{"model": "qwen2.5vl:3b", "message": map[string]any{"role": "assistant", "content": answer}})
	}))
	defer ollama.Close()

	e := &Enricher{
		Media: media.New(5*time.Second, 1<<20, 4, true),
		Judge: judge.NewOllama(ollama.URL, "qwen2.5vl:3b", "Indonesia", 1, 5*time.Second).WithoutCodeCheck(),
		Code:  &fakeCode{seen: map[string]string{}},
	}
	product := func(id, uri string) map[string]any {
		return map[string]any{"id": id, "descriptor": map[string]any{
			"name": id, "mediaFile": []any{map[string]any{"uri": uri}}}}
	}
	catalog := map[string]any{"resources": []any{
		product("slow", images.URL+"/slow.jpg"),
		product("fast", images.URL+"/fast.jpg"),
	}}
	r := e.Run(context.Background(), catalog)

	if slowBeforeJudge {
		t.Error("the fast product was not judged while the slow image was still downloading")
	}
	if len(r.Facts.Media) != 2 || len(r.Facts.Code) != 2 || len(r.Facts.Judge) != 2 || len(r.Errors) != 0 {
		t.Fatalf("facts: media %d, code %d, judge %d, errors %v", len(r.Facts.Media), len(r.Facts.Code), len(r.Facts.Judge), r.Errors)
	}
	for _, id := range []string{"slow", "fast"} {
		if v := r.Facts.Judge[id]; !v.ImageChecked || v.CodeCheck.Classification != "" {
			t.Errorf("%s: verdict %+v, want the image checked and no code answer", id, v)
		}
	}
	if len(withImage) != 2 {
		t.Errorf("requests with an image: %d, want 2 (the AI reuses the downloaded images)", len(withImage))
	}
}
