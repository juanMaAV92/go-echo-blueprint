package tracing

import (
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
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
