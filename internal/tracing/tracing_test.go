package tracing

import (
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestUnsampled(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample())), sdktrace.WithSpanProcessor(rec)).Tracer("t")
	_, dropped := tracer.Start(Unsampled(t.Context()), "poll")
	dropped.End()
	_, kept := tracer.Start(t.Context(), "request")
	kept.End()
	if spans := rec.Ended(); len(spans) != 1 || spans[0].Name() != "request" {
		t.Errorf("got %d spans", len(spans))
	}
}

func TestUnsampled_EachOneHasItsOwnTrace(t *testing.T) {
	first := trace.SpanContextFromContext(Unsampled(t.Context()))
	second := trace.SpanContextFromContext(Unsampled(t.Context()))
	if !first.IsValid() || !second.IsValid() || first.IsSampled() || first.TraceID() == second.TraceID() {
		t.Errorf("got %v and %v: the log could not tell them apart", first, second)
	}
}
