// Command catalog-quality runs the catalog quality service: it scores a
// catalog against the published Rego rule set (POST /check) and publishes
// that rule set (GET /rules) so anyone can run the same checks.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/remiges-tech/logharbour/logharbour"

	"github.com/ion/winroom/catalog-quality/internal/enrich"
	"github.com/ion/winroom/catalog-quality/internal/handlers"
	"github.com/ion/winroom/catalog-quality/internal/judge"
	"github.com/ion/winroom/catalog-quality/internal/logctx"
	"github.com/ion/winroom/catalog-quality/internal/media"
	"github.com/ion/winroom/catalog-quality/internal/quality"
	"github.com/ion/winroom/catalog-quality/internal/rules"
)

func main() {
	port := getEnv("PORT", "8088")
	rulesDir := os.Getenv("RULES_DIR")
	maxBodyBytes := getEnvInt64("MAX_BODY_BYTES", 10<<20)
	checkTimeout := time.Duration(getEnvInt64("CHECK_TIMEOUT_SECONDS", 300)) * time.Second

	logger := newLogger(getEnv("LOG_LEVEL", "info"))

	mods, err := rules.Load(rulesDir)
	if err != nil {
		logger.Crit().LogActivity("cannot load rule set", map[string]any{"error": err.Error(), "rulesDir": rulesDir})
		os.Exit(1)
	}
	ctx := context.Background()
	assessor, err := quality.New(ctx, mods)
	if err != nil {
		logger.Crit().LogActivity("cannot compile rule set", map[string]any{"error": err.Error()})
		os.Exit(1)
	}
	// An empty catalog yields the rule set's own id and version, which
	// GET /rules publishes alongside the source.
	empty, err := assessor.Assess(ctx, map[string]any{}, nil, time.Now())
	if err != nil {
		logger.Crit().LogActivity("cannot read rule set version", map[string]any{"error": err.Error()})
		os.Exit(1)
	}

	mux := http.NewServeMux()
	enricher := newEnricher(logger)
	handlers.New(assessor, enricher, empty.RuleSet, mods, maxBodyBytes, logger).Register(mux)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           withRequestLog(withDeadline(mux, checkTimeout), logger),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Fetching images and asking the judge can take a while on a
		// large catalog; the request deadline ends the work first.
		WriteTimeout: checkTimeout + 15*time.Second,
		IdleTimeout:  120 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.LogActivity("catalog-quality listening", map[string]any{
			"addr":                srv.Addr,
			"ruleSet":             empty.RuleSet.ID,
			"ruleSetVersion":      empty.RuleSet.Version,
			"ruleFiles":           len(mods),
			"checkTimeoutSeconds": int(checkTimeout.Seconds()),
			"maxBodyBytes":        maxBodyBytes,
			"logLevel":            getEnv("LOG_LEVEL", "info"),
		})
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-serverErr:
		if err != nil {
			logger.Crit().LogActivity("server exited unexpectedly", map[string]any{"error": err.Error()})
			os.Exit(1)
		}
	case <-stop:
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Err().LogActivity("graceful shutdown failed", map[string]any{"error": err.Error()})
		}
	}
}

// withDeadline bounds every request's work, including the image fetches
// and judge calls made on its behalf.
func withDeadline(next http.Handler, d time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), d)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withRequestLog gives every request an id -- the caller's X-Request-ID,
// or a new one -- returns it in the X-Request-ID response header, puts a
// logger carrying it (as traceId) in the request context, and logs the
// request when it ends. Every log line written while serving the request
// carries the same traceId, so `grep <id>` shows one check from start to
// end.
func withRequestLog(next http.Handler, logger *logharbour.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if id == "" || len(id) > 64 {
			id = newRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		reqLogger := logger.WithTraceID(id).WithRemoteIP(remoteIP(r))
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(logctx.With(r.Context(), reqLogger)))

		fields := map[string]any{
			"method":     r.Method,
			"path":       r.URL.Path,
			"status":     rec.status,
			"durationMs": logctx.Ms(start),
			"bytesOut":   rec.bytes,
		}
		if r.URL.Path == "/healthz" {
			reqLogger.Debug0().LogActivity("request finished", fields)
			return
		}
		switch {
		case rec.status >= 500:
			reqLogger.Err().LogActivity("request finished", fields)
		case rec.status >= 400:
			reqLogger.Warn().LogActivity("request finished", fields)
		default:
			reqLogger.LogActivity("request finished", fields)
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

func newRequestID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b)
}

func remoteIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// newEnricher configures the fact gathering the content checks use.
//
//	MEDIA_CHECKS          fetch and measure images (default true)
//	MEDIA_TIMEOUT_SECONDS per-image connect/response timeout (default 10)
//	MEDIA_MAX_BYTES       largest image fetched (default 10 MB)
//	MEDIA_MAX_IMAGES      images fetched per catalog (default 500)
//	MEDIA_CONCURRENCY     parallel fetches (default 8)
//	MEDIA_ALLOW_PRIVATE   allow image URLs on private or loopback addresses
//	                      (default false; for local testing only)
//	JUDGE_ENABLED         ask a model about each product (default false)
//	JUDGE_PROVIDER        ollama (local open model, default) or anthropic (Claude API)
//	JUDGE_MODEL           default qwen2.5vl:3b for ollama, claude-opus-5-5 for anthropic
//	OLLAMA_URL            default http://ollama:11434
//	JUDGE_TIMEOUT_SECONDS per-product timeout for ollama (default 180)
//	JUDGE_IMAGE_SIDE      image size sent to ollama, longer side in px (default 448)
//	JUDGE_MARKET          where legality is judged (default Indonesia)
//	JUDGE_MAX_PRODUCTS    products judged per catalog (default 100)
//	JUDGE_CONCURRENCY     parallel model calls (default 4)
func newEnricher(logger *logharbour.Logger) *enrich.Enricher {
	e := &enrich.Enricher{}
	if getEnvBool("MEDIA_CHECKS", true) {
		e.Media = media.New(
			time.Duration(getEnvInt64("MEDIA_TIMEOUT_SECONDS", 10))*time.Second,
			getEnvInt64("MEDIA_MAX_BYTES", 10<<20),
			int(getEnvInt64("MEDIA_CONCURRENCY", 8)),
			getEnvBool("MEDIA_ALLOW_PRIVATE", false),
		)
		e.MaxImages = int(getEnvInt64("MEDIA_MAX_IMAGES", 500))
		logger.LogActivity("image checks enabled", map[string]any{
			"timeoutSeconds": getEnvInt64("MEDIA_TIMEOUT_SECONDS", 10),
			"maxBytes":       getEnvInt64("MEDIA_MAX_BYTES", 10<<20),
			"concurrency":    getEnvInt64("MEDIA_CONCURRENCY", 8),
			"maxImages":      e.MaxImages,
			"allowPrivate":   getEnvBool("MEDIA_ALLOW_PRIVATE", false),
		})
	} else {
		logger.Warn().LogActivity("image checks disabled (MEDIA_CHECKS=false): image checks will be reported as not run", nil)
	}
	if getEnvBool("JUDGE_ENABLED", false) {
		provider := strings.ToLower(getEnv("JUDGE_PROVIDER", "ollama"))
		market := getEnv("JUDGE_MARKET", "Indonesia")
		var (
			model       string
			concurrency int
		)
		switch provider {
		case "anthropic":
			model = getEnv("JUDGE_MODEL", "claude-opus-5-5")
			concurrency = int(getEnvInt64("JUDGE_CONCURRENCY", 4))
			e.Judge = judge.NewClaude(model, market, concurrency)
			if strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")) == "" {
				logger.Warn().LogActivity("JUDGE_PROVIDER=anthropic but ANTHROPIC_API_KEY is empty: AI checks will fail unless another credential source is configured", nil)
			}
		case "ollama":
			model = getEnv("JUDGE_MODEL", "qwen2.5vl:3b")
			// A smaller image keeps a CPU-only local model to seconds
			// per product.
			if e.Media != nil {
				e.Media.PreviewSide = int(getEnvInt64("JUDGE_IMAGE_SIDE", 448))
			}
			ollamaURL := getEnv("OLLAMA_URL", "http://ollama:11434")
			concurrency = int(getEnvInt64("JUDGE_CONCURRENCY", 1))
			o := judge.NewOllama(ollamaURL, model, market, concurrency,
				time.Duration(getEnvInt64("JUDGE_TIMEOUT_SECONDS", 180))*time.Second)
			e.Judge = o
			// Say at startup, not on the first check, when the model
			// server is down or the model was never pulled.
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				if err := o.Ready(ctx); err != nil {
					logger.Warn().LogActivity("ollama not ready: AI checks will fail until this is fixed", map[string]any{
						"ollamaUrl": ollamaURL, "model": model, "error": err.Error(),
						"fix": "start the ollama container and run: docker exec <ollama container> ollama pull " + model,
					})
					return
				}
				logger.LogActivity("ollama ready", map[string]any{"ollamaUrl": ollamaURL, "model": model})
			}()
		default:
			logger.Crit().LogActivity("unknown JUDGE_PROVIDER", map[string]any{"provider": provider})
			os.Exit(1)
		}
		e.MaxJudged = int(getEnvInt64("JUDGE_MAX_PRODUCTS", 100))
		logger.LogActivity("product judge enabled", map[string]any{
			"provider": provider, "model": model, "market": market, "maxProducts": e.MaxJudged,
			"concurrency": concurrency,
		})
	} else {
		logger.Warn().LogActivity("product judge disabled (JUDGE_ENABLED=false): image match, AI legality and AI contradiction checks will be reported as not run", nil)
	}
	return e
}

func newLogger(level string) *logharbour.Logger {
	priority := logharbour.Info
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		priority = logharbour.Debug0
	case "warn", "warning":
		priority = logharbour.Warn
	case "error", "err":
		priority = logharbour.Err
	}
	ctx := logharbour.NewLoggerContext(priority)
	ctx.SetDebugMode(priority == logharbour.Debug0)
	return logharbour.NewLoggerWithFallback(ctx, "catalog-quality", logharbour.NewFallbackWriter(os.Stdout, os.Stderr))
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt64(key string, fallback int64) int64 {
	if n, err := strconv.ParseInt(os.Getenv(key), 10, 64); err == nil && n > 0 {
		return n
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if b, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(key))); err == nil {
		return b
	}
	return fallback
}
