// Package logctx carries the request's logger through a context, so the
// image inspector and the judge log with the same request id (the log's
// traceId) as the handler that started the check. Grep the logs for one
// request id to see everything that happened while checking one catalog.
package logctx

import (
	"context"
	"io"
	"time"

	"github.com/remiges-tech/logharbour/logharbour"
)

type key struct{}

// discard is used when no logger was attached (unit tests).
var discard = logharbour.NewLogger(logharbour.NewLoggerContext(logharbour.Crit), "catalog-quality", io.Discard)

// With returns ctx carrying logger.
func With(ctx context.Context, logger *logharbour.Logger) context.Context {
	return context.WithValue(ctx, key{}, logger)
}

// From returns the logger ctx carries, or one that discards everything.
func From(ctx context.Context) *logharbour.Logger {
	if l, ok := ctx.Value(key{}).(*logharbour.Logger); ok && l != nil {
		return l
	}
	return discard
}

// FromOr returns the logger ctx carries, or fallback when it carries none.
func FromOr(ctx context.Context, fallback *logharbour.Logger) *logharbour.Logger {
	if l, ok := ctx.Value(key{}).(*logharbour.Logger); ok && l != nil {
		return l
	}
	return fallback
}

// Ms is the time since start in whole milliseconds, for durationMs fields.
func Ms(start time.Time) int64 {
	return time.Since(start).Milliseconds()
}

// Remaining is the time left before ctx's deadline in whole seconds, or -1
// when ctx has none.
func Remaining(ctx context.Context) int64 {
	if d, ok := ctx.Deadline(); ok {
		return int64(time.Until(d).Seconds())
	}
	return -1
}
