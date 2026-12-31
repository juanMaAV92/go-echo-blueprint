package events

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/juanMaAV92/go-blueprint/internal/jobs"
	"github.com/juanMaAV92/go-blueprint/internal/tracing"
	apperrors "github.com/juanMaAV92/go-utils/errors"
	"github.com/juanMaAV92/go-utils/httpclient"
	"github.com/juanMaAV92/go-utils/postgres"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxDelivering = 5
	maxAttempts   = 10
	maxBackoff    = 300 // seconds
	reservation   = time.Minute
	retentionDays = 7
	cleanUpBatch  = 1000
	recordTimeout = 5 * time.Second
)

// errStopping undoes a reservation, so that no attempt is spent on it.
var errStopping = errors.New("events: stopping")

// Start delivers what is published, by this instance or by any other, until Stop. Several
// instances can do it at once. It looks for events every second, and delivers up to 5 at a
// time; no connection is held while a handler runs.
func (b *Bus) Start() {
	ctx, cancel := context.WithCancel(tracing.Unsampled(context.Background()))
	b.stopTicking = cancel
	b.deliverDue()
	b.ticking.Go(func() {
		jobs.Every(ctx, b.log, "outbox", time.Second, func(context.Context) { b.deliverDue() })
	})
	b.ticking.Go(func() { jobs.Every(ctx, b.log, "outbox_cleanup", time.Minute, b.CleanUp) })
}

// deliverDue starts one more worker, if there is a free slot. It does not wait for it.
func (b *Bus) deliverDue() {
	select {
	case b.delivering <- struct{}{}:
	default:
		return
	}
	go func() {
		defer func() { <-b.delivering }()
		b.work(b.deliverDue)
	}()
}

// RunOnce delivers what is due, one by one, and returns how many events it took. It is for
// tests, which then do not have to wait for Start.
func (b *Bus) RunOnce(ctx context.Context) int {
	select {
	case b.delivering <- struct{}{}:
	case <-ctx.Done():
		return 0
	}
	defer func() { <-b.delivering }()
	return b.work(func() {})
}

// work delivers while there is something due. more is called for each event taken: there may
// be others that someone else can deliver meanwhile.
func (b *Bus) work(more func()) (taken int) {
	ctx := tracing.Unsampled(b.ctx)
	for !b.closed.Load() {
		var row *stored
		err := b.db.Tx(ctx, func(ctx context.Context) (err error) {
			row, err = b.reserve(ctx)
			if err == nil && row != nil && b.closed.Load() {
				return errStopping
			}
			return err
		})
		switch {
		case errors.Is(err, errStopping):
			return taken
		case errors.Is(err, postgres.ErrBusy):
			b.log.Warning(ctx, "events.outbox", "the database is busy, this round is skipped")
			return taken
		case err != nil:
			b.log.Error(ctx, "events.outbox", "the events could not be read", "error_type", describe(err))
			return taken
		case row == nil:
			return taken
		}
		taken++
		more()
		b.deliver(row)
	}
	return taken
}

func (b *Bus) deliver(row *stored) {
	ctx := b.ctx
	if row.Traceparent != nil {
		ctx = propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{"traceparent": *row.Traceparent})
	}
	ctx, span := b.tracer.Start(ctx, "outbox "+row.Handler, trace.WithSpanKind(trace.SpanKindConsumer))
	defer span.End()
	names := []any{"outbox_id", row.ID.String(), "event", row.Event, "handler", row.Handler, "attempt", row.Attempt}
	if row.Failed {
		span.SetStatus(codes.Error, "no result")
		b.log.Error(ctx, "events.outbox", "event not delivered: its last attempt left no result", names...)
		return
	}
	failure := b.handle(ctx, row)

	// The result is stored even if the handler was cancelled by Stop.
	recording, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	final := row.Attempt >= maxAttempts
	retryIn := backoff(row.Attempt)
	var recorded bool
	var err error
	if failure == nil {
		recorded, err = b.markSent(recording, row)
	} else {
		reason := describe(failure)
		span.SetStatus(codes.Error, reason)
		names = append(names, "error_type", reason)
		recorded, err = b.markFailed(recording, row, reason, retryIn, final)
	}
	switch {
	case err != nil:
		b.log.Warning(ctx, "events.outbox", "result not stored: the event is delivered again when its reservation ends",
			append(names, "store_error", describe(err))...)
	case !recorded:
		b.log.Warning(ctx, "events.outbox", "late result ignored: the reservation ended and the event was taken again", names...)
	case failure == nil:
		b.log.Debug(ctx, "events.outbox", "event delivered", names...)
	case final:
		b.log.Error(ctx, "events.outbox", "event not delivered: no attempts left", names...)
	default:
		b.log.Warning(ctx, "events.outbox", "delivery failed, it will be retried", append(names, "retry_in_s", retryIn)...)
	}
}

var (
	errNoHandler  = errors.New("no such handler")
	errUnreadable = errors.New("unreadable event")
)

// handle calls the handler of a row. One that this version does not have is a failed attempt
// and no more: during a deploy another instance may have it.
func (b *Bus) handle(ctx context.Context, row *stored) error {
	h := b.byName[row.Handler]
	if h == nil || h.event != row.Event {
		return errNoHandler
	}
	e, err := h.decode(row.Payload)
	if err != nil {
		return errUnreadable
	}
	return b.call(ctx, h, e, Delivery{ID: row.ID, Attempt: row.Attempt})
}

// CleanUp deletes up to 1000 events delivered more than 7 days ago. Start calls it every
// minute. The failed ones stay for someone to look at them.
func (b *Bus) CleanUp(ctx context.Context) {
	if _, err := b.deleteSent(ctx); err != nil && ctx.Err() == nil {
		b.log.Warning(ctx, "events.outbox", "the delivered events were not deleted", "error_type", describe(err))
	}
}

// backoff is the wait after a failed attempt: 2, 4, 8… seconds, 5 minutes at most.
func backoff(attempt int) int {
	return min(1<<min(attempt, 20), maxBackoff)
}

// describe says what a failure was without its message: the types of the errors and the
// codes that are known to be safe.
func describe(err error) string {
	for _, own := range []error{errPanic, errNoHandler, errUnreadable, context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, own) {
			return own.Error()
		}
	}
	root := err
	for next := errors.Unwrap(root); next != nil; next = errors.Unwrap(root) {
		root = next
	}
	parts := []string{fmt.Sprintf("%T", root)}
	if e, ok := errors.AsType[*apperrors.ErrorResponse](err); ok && e != nil {
		parts = append(parts, "code="+e.Code)
	}
	if e, ok := errors.AsType[*httpclient.StatusError](err); ok {
		parts = append(parts, fmt.Sprintf("client=%s status=%d", e.Service, e.StatusCode))
	}
	if e, ok := errors.AsType[*postgres.Error](err); ok {
		parts = append(parts, "sqlstate="+e.Code)
	}
	return strings.Join(parts, " ")
}
