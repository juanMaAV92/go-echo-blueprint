// Package tracing has what the traces of the service need besides the telemetry package.
package tracing

import (
	"context"
	"crypto/rand"

	"go.opentelemetry.io/otel/trace"
)

// Unsampled returns a context whose spans are not exported. It is for the queries that
// repeat by themselves, such as those that look for work: each would be a trace of its own.
// Every context has its own trace id, to find in the log the lines of one of them.
func Unsampled(ctx context.Context) context.Context {
	config := trace.SpanContextConfig{} // without the sampled flag
	_, _ = rand.Read(config.TraceID[:]) // it never fails
	_, _ = rand.Read(config.SpanID[:])
	return trace.ContextWithRemoteSpanContext(ctx, trace.NewSpanContext(config))
}
