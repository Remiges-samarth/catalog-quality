package handlers

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/remiges-tech/logharbour/logharbour"

	"github.com/ion/winroom/catalog-quality/internal/quality"
	"github.com/ion/winroom/catalog-quality/internal/rules"
)

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	mods, err := rules.Load("")
	if err != nil {
		t.Fatal(err)
	}
	a, err := quality.New(context.Background(), mods)
	if err != nil {
		t.Fatal(err)
	}
	logger := logharbour.NewLogger(logharbour.NewLoggerContext(logharbour.Err), "test", io.Discard)
	mux := http.NewServeMux()
	New(a, nil, quality.RuleSet{ID: "ion-catalog-quality", Version: "2.0.0"}, mods, 1<<20, logger).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckAcceptsGzippedEnvelope(t *testing.T) {
	srv := newServer(t)

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte(`{"catalogId": "c1", "version": 2, "catalog": {"id": "c1", "descriptor": {"name": "C"}, "provider": {"id": "p", "descriptor": {"name": "P"}}}}`))
	_ = gz.Close()

	resp, err := http.Post(srv.URL+"/check", "application/json", &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	var r quality.Report
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if r.CatalogID != "c1" || r.Score != 100 {
		t.Fatalf("catalogId %q score %d; want c1 and 100", r.CatalogID, r.Score)
	}
}

func TestCheckRejectsNonObject(t *testing.T) {
	resp, err := http.Post(newServer(t).URL+"/check", "application/json", strings.NewReader(`[1, 2]`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d; want 400", resp.StatusCode)
	}
}

func TestRulesArePublished(t *testing.T) {
	srv := newServer(t)

	resp, err := http.Get(srv.URL + "/rules/quality.rego")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "package ion.catalog.quality") {
		t.Fatalf("status %d, body starts %q", resp.StatusCode, string(body[:min(len(body), 60)]))
	}
	if v := resp.Header.Get("X-Rule-Set-Version"); v != "2.0.0" {
		t.Fatalf("X-Rule-Set-Version %q", v)
	}

	resp, err = http.Get(srv.URL + "/rules/nope.rego")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status %d; want 404", resp.StatusCode)
	}
}
