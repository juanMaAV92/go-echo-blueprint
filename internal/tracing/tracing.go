// Package tracing has what the traces of the service need besides the telemetry package.
package tracing

import (
	"context"

	"go.opentelemetry.io/otel/trace"
)

// Unsampled returns a context whose spans are not exported. It is for the queries that
// repeat by themselves, such as those that look for work: each would be a trace of its own.
func Unsampled(ctx context.Context) context.Context {
	return trace.ContextWithRemoteSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}, // without the sampled flag
	}))
}
