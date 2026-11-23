// Package handlers is the service's HTTP surface: POST /check scores a
// catalog, GET /rules and GET /rules/{name} publish the rule set it
// scores against.
package handlers

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/remiges-tech/logharbour/logharbour"

	"github.com/ion/winroom/catalog-quality/internal/enrich"
	"github.com/ion/winroom/catalog-quality/internal/logctx"
	"github.com/ion/winroom/catalog-quality/internal/quality"
	"github.com/ion/winroom/catalog-quality/internal/rules"
)

// ruleTimeout bounds one evaluation of the rules.
const ruleTimeout = 30 * time.Second

// Handler serves the quality endpoints.
type Handler struct {
	assessor     *quality.Assessor
	enricher     *enrich.Enricher
	ruleSet      quality.RuleSet
	modules      []rules.Module
	maxBodyBytes int64
	logger       *logharbour.Logger
	now          func() time.Time
}

// New builds a Handler. ruleSet and modules are what GET /rules
// publishes; assessor must have been built from the same modules.
// enricher gathers the facts the content checks need; nil skips them.
func New(assessor *quality.Assessor, enricher *enrich.Enricher, ruleSet quality.RuleSet, modules []rules.Module, maxBodyBytes int64, logger *logharbour.Logger) *Handler {
	return &Handler{assessor: assessor, enricher: enricher, ruleSet: ruleSet, modules: modules, maxBodyBytes: maxBodyBytes, logger: logger, now: time.Now}
}

// Register adds the routes to mux.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /check", h.check)
	mux.HandleFunc("GET /rules", h.listRules)
	mux.HandleFunc("GET /rules/{name}", h.getRule)
}

// check scores the catalog in the request body. The body is a Catalog
// object or a catalog file envelope ({"catalogId", "version", "catalog"}),
// plain or gzip-compressed (a published .json.gz file can be posted as is).
func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	logger := logctx.FromOr(r.Context(), h.logger)
	started := time.Now()

	body, gzipped, err := readBody(http.MaxBytesReader(w, r.Body, h.maxBodyBytes), h.maxBodyBytes)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			logger.Warn().LogActivity("check rejected: request body too large", map[string]any{"maxBodyBytes": h.maxBodyBytes, "setting": "MAX_BODY_BYTES"})
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return
		}
		logger.Warn().LogActivity("check rejected: cannot read request body", map[string]any{"error": err.Error()})
		writeError(w, http.StatusBadRequest, "cannot read request body: "+err.Error())
		return
	}

	var catalog map[string]any
	if err := json.Unmarshal(body, &catalog); err != nil {
		logger.Warn().LogActivity("check rejected: body is not a JSON object", map[string]any{
			"error": err.Error(), "bodyBytes": len(body), "bodyStart": snippet(body, 200),
		})
		writeError(w, http.StatusBadRequest, "request body must be a JSON object: "+err.Error())
		return
	}

	inner, envelopeID := quality.Unwrap(catalog)
	catalogID, _ := inner["id"].(string)
	if envelopeID != "" {
		catalogID = envelopeID
	}
	resources, _ := inner["resources"].([]any)
	offers, _ := inner["offers"].([]any)
	received := map[string]any{
		"catalogId": catalogID,
		"envelope":  envelopeID != "",
		"bodyBytes": len(body),
		"gzip":      gzipped,
		"resources": len(resources),
		"offers":    len(offers),
	}
	if _, ok := inner["resources"]; !ok {
		received["warning"] = "no resources array: nothing to check (is the catalog nested somewhere other than the body or body.catalog?)"
		logger.Warn().LogActivity("check started", received)
	} else {
		logger.LogActivity("check started", received)
	}

	var (
		facts                         any
		imagesChecked, productsJudged int
	)
	if h.enricher != nil {
		res := h.enricher.Run(logctx.With(r.Context(), logger), inner)
		facts = res.Facts
		imagesChecked, productsJudged = len(res.Facts.Media), len(res.Facts.Judge)
		if len(res.Errors) > 0 {
			errs := make([]string, 0, len(res.Errors))
			for _, e := range res.Errors {
				errs = append(errs, e.Error())
			}
			logger.Warn().LogActivity("some products could not be judged", map[string]any{"count": len(errs), "errors": errs})
		}
	}

	// The rules get their own budget, so slow fact gathering cannot
	// leave them without time.
	ruleCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), ruleTimeout)
	defer cancel()
	ruleStart := time.Now()
	report, err := h.assessor.Assess(ruleCtx, catalog, facts, h.now())
	if err != nil {
		logger.Err().LogActivity("quality assessment failed", map[string]any{
			"catalogId": catalogID, "error": err.Error(), "rulesMs": logctx.Ms(ruleStart),
			"rulesTimedOut": ruleCtx.Err() != nil,
		})
		writeError(w, http.StatusInternalServerError, "assessment failed")
		return
	}

	failedByCode := map[string]int{}
	for _, f := range report.Findings {
		failedByCode[f.Code]++
	}
	notRunByCode := map[string]int{}
	for _, it := range report.Items {
		for _, c := range it.NotRun {
			notRunByCode[c]++
		}
	}
	logger.Debug0().LogActivity("findings", map[string]any{"catalogId": report.CatalogID, "findings": report.Findings})

	done := map[string]any{
		"catalogId":      report.CatalogID,
		"score":          report.Score,
		"checksRun":      report.ChecksRun,
		"checksFailed":   report.ChecksFailed,
		"checksNotRun":   report.ChecksNotRun,
		"items":          len(report.Items),
		"findingsByCode": failedByCode,
		"notRunByCode":   notRunByCode,
		"ruleSet":        report.RuleSet.Version,
		"rulesMs":        logctx.Ms(ruleStart),
		"totalMs":        logctx.Ms(started),
		"imagesChecked":  imagesChecked,
		"productsJudged": productsJudged,
	}
	logger.LogActivity("catalog assessed", done)
	writeJSON(w, http.StatusOK, report)
}

// snippet returns the start of b for a log line.
func snippet(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

func (h *Handler) listRules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ruleSet": h.ruleSet, "modules": h.modules})
}

// getRule serves one Rego file as plain text, ready for `opa eval`.
func (h *Handler) getRule(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	for _, m := range h.modules {
		if m.Name == name {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Rule-Set-Version", h.ruleSet.Version)
			_, _ = io.WriteString(w, m.Source)
			return
		}
	}
	writeError(w, http.StatusNotFound, "no rule file "+name)
}

// readBody reads the whole body, decompressing it when it starts with the
// gzip magic bytes. The decompressed size is capped at limit too, so a
// small compressed body cannot expand without bound.
func readBody(r io.Reader, limit int64) (body []byte, gzipped bool, err error) {
	br := bufio.NewReader(r)
	magic, _ := br.Peek(2)
	if !bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		body, err = io.ReadAll(br)
		return body, false, err
	}
	gz, err := gzip.NewReader(br)
	if err != nil {
		return nil, true, err
	}
	defer gz.Close()
	body, err = io.ReadAll(io.LimitReader(gz, limit+1))
	if err != nil {
		return nil, true, err
	}
	if int64(len(body)) > limit {
		return nil, true, &http.MaxBytesError{Limit: limit}
	}
	return body, true, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
