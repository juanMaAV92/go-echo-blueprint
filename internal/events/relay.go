package events

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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
// instances can do it at once. It looks for events every second and, while there are more, as
// soon as it has room for them. No connection is held while a handler runs.
func (b *Bus) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	b.stopTicking = cancel
	b.tick()
	b.ticking.Go(func() {
		jobs.Every(ctx, b.log, "outbox", time.Second, func(context.Context) { b.tick() })
	})
	b.ticking.Go(func() { jobs.Every(tracing.Unsampled(ctx), b.log, "outbox_cleanup", time.Minute, b.CleanUp) })
}

// tick starts a round, unless one is still running, and does not wait for it: with every slot
// taken by slow handlers a round lasts as long as they do. Stop waits for its slots.
func (b *Bus) tick() {
	if !b.round.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer b.round.Store(false)
		b.deliverDue(func(deliver func()) { go deliver() })
	}()
}

// RunOnce delivers what is due, waits for it and returns how many events it took. It is for
// tests, which then do not have to wait for Start.
func (b *Bus) RunOnce(context.Context) int {
	var running sync.WaitGroup
	defer running.Wait()
	return b.deliverDue(running.Go)
}

// deliverDue takes what is due until there is no more, and calls start for each event. It only
// reserves those that have a free slot, so that each one is delivered right away and has its
// whole reservation. It waits for a slot if there is none.
func (b *Bus) deliverDue(start func(deliver func())) (taken int) {
	for {
		free := b.takeSlots()
		if free == 0 {
			return taken
		}
		rows := b.reserveDue(free)
		b.freeSlots(free - len(rows))
		for i := range rows {
			start(func() {
				defer b.freeSlots(1)
				b.deliver(&rows[i])
			})
		}
		taken += len(rows)
		if len(rows) < free {
			return taken
		}
	}
}

// takeSlots waits for one slot and takes every other that is free. It returns 0 if the Bus is
// stopping.
func (b *Bus) takeSlots() (n int) {
	select {
	case b.delivering <- struct{}{}:
	case <-b.stopping:
		return 0
	}
	for n = 1; n < cap(b.delivering); n++ {
		select {
		case b.delivering <- struct{}{}:
			continue
		default:
		}
		break
	}
	if b.closed.Load() {
		b.freeSlots(n)
		return 0
	}
	return n
}

func (b *Bus) freeSlots(n int) {
	for range n {
		<-b.delivering
	}
}

// reserveDue returns no rows if something fails: the next round tries again.
func (b *Bus) reserveDue(limit int) (rows []stored) {
	ctx := tracing.Unsampled(b.ctx)
	err := b.db.Tx(ctx, func(ctx context.Context) (err error) {
		rows, err = b.reserve(ctx, limit)
		if err == nil && len(rows) > 0 && b.closed.Load() {
			return errStopping
		}
		return err
	})
	switch {
	case err == nil:
		return rows
	case errors.Is(err, errStopping):
	case errors.Is(err, postgres.ErrBusy):
		b.log.Warning(ctx, "events.outbox", "the database is busy, this round is skipped")
	default:
		b.log.Error(ctx, "events.outbox", "the events could not be read", "error_type", describe(err))
	}
	return nil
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

	final := row.Attempt >= maxAttempts
	r := &result{row: row, status: "SENT"}
	if failure != nil {
		reason := describe(failure)
		span.SetStatus(codes.Error, reason)
		names = append(names, "error_type", reason)
		r.status, r.reason, r.retryIn = "PENDING", &reason, backoff(row.Attempt)
		if final {
			r.status = "FAILED"
		}
	}
	recorded, err := b.record(r)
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
		b.log.Warning(ctx, "events.outbox", "delivery failed, it will be retried", append(names, "retry_in_s", r.retryIn)...)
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
