// Package events tells other parts of the service that something happened.
//
//	          Guarantee                                             Use it for
//	Publish   stored in the transaction, delivered at least once    emails, audit, starting something
//	Notify    in memory, after the commit; it may be lost           refreshing something, clearing a cache
//
// If the transaction is rolled back, neither is delivered.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-utils/logger"
	"github.com/juanMaAV92/go-utils/postgres"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	// maxDelivering is how many published events this instance delivers at a time. It is also the
	// most calls at a time that a service called by the handlers gets from it.
	maxDelivering = 50
	maxNotifying  = 100
	maxName       = 100 // size of the columns

	// handlerTimeout ends a slow handler before its reservation does. Otherwise the event
	// would be delivered again while the first delivery is still running.
	handlerTimeout = reservation - 10*time.Second
)

// Event is something that happened. EventName is the name it is stored with, and must not
// change while there are events waiting. It must work on the zero value.
type Event interface{ EventName() string }

// Delivery is one call to a handler. For a published event, ID is the same in every attempt:
// send it as the idempotency key to whoever must not act twice. Attempt starts at 1.
type Delivery struct {
	ID      uuid.UUID
	Attempt int
}

// Bus takes the events to their handlers.
type Bus struct {
	db     *postgres.DB
	log    logger.Logger
	tracer trace.Tracer

	byName  map[string]*handler
	byEvent map[string][]*handler

	// A slot is held from before the work begins until it has ended. Whoever holds one looks
	// at closed next, so Stop, which first closes, either waits for the work or prevents it.
	delivering, notifying chan struct{}
	closed                atomic.Bool
	stopping              chan struct{} // closed together with closed
	stopOnce              sync.Once
	round                 atomic.Bool // someone is looking for events

	resultsMu sync.Mutex
	results   []*result // waiting to be stored
	recording bool      // someone is storing them

	ctx    context.Context // of the handlers; it ends if Stop runs out of time
	cancel context.CancelFunc

	stopTicking context.CancelFunc
	ticking     sync.WaitGroup
}

type handler struct {
	name, event string
	decode      func(payload []byte) (Event, error)
	call        func(ctx context.Context, e Event, d Delivery) error
}

// NewBus returns a Bus. Register the handlers with On and then call Start.
func NewBus(db *postgres.DB, log logger.Logger) *Bus {
	b := &Bus{
		db: db, log: log, tracer: otel.Tracer("github.com/juanMaAV92/go-blueprint/internal/events"),
		byName: map[string]*handler{}, byEvent: map[string][]*handler{},
		delivering: make(chan struct{}, maxDelivering), notifying: make(chan struct{}, maxNotifying),
		stopping: make(chan struct{}),
	}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	return b
}

// On registers a handler for the events of type E, before Start. Its name identifies its copy
// of each stored event: do not change it while there are events waiting. It panics if the name
// is not valid or is taken.
//
// A handler of a published event returns an error to be called again later, so it must accept
// the same event more than once. It has 50 seconds. What is kept of a failure is the type of
// the error, never its message, which could quote personal data.
func On[E Event](b *Bus, name string, fn func(ctx context.Context, e E, d Delivery) error) {
	var zero E
	event := zero.EventName()
	if name == "" || len(name) > maxName || event == "" || len(event) > maxName {
		panic(fmt.Sprintf("events: the names %q and %q must have 1 to %d characters", name, event, maxName))
	}
	if b.byName[name] != nil {
		panic(fmt.Sprintf("events: two handlers are named %q", name))
	}
	h := &handler{
		name: name, event: event,
		decode: func(payload []byte) (Event, error) {
			var e E
			err := json.Unmarshal(payload, &e)
			return e, err
		},
		call: func(ctx context.Context, e Event, d Delivery) error { return fn(ctx, e.(E), d) },
	}
	b.byName[name] = h
	b.byEvent[event] = append(b.byEvent[event], h)
}

func (b *Bus) handlersOf(e Event) ([]*handler, error) {
	handlers := b.byEvent[e.EventName()]
	if len(handlers) == 0 {
		return nil, fmt.Errorf("events: nobody handles %s", e.EventName())
	}
	return handlers, nil
}

// Publish stores e in the transaction of ctx, once per handler. Each handler receives it about
// a second after the commit, and is retried on its own.
func (b *Bus) Publish(ctx context.Context, e Event) error {
	handlers, err := b.handlersOf(e)
	if err != nil {
		return err
	}
	if !postgres.InTx(ctx) {
		return fmt.Errorf("events: %s was published outside a transaction", e.EventName())
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("events: %s cannot be stored: %w", e.EventName(), err)
	}
	return b.insert(ctx, e.EventName(), handlers, payload, traceparent(ctx))
}

// Notify calls the handlers of e in the background, after the commit if ctx has a transaction.
// It is lost if a handler fails, if there are already 100 running or if the service stops.
func (b *Bus) Notify(ctx context.Context, e Event) error {
	handlers, err := b.handlersOf(e)
	if err != nil {
		return err
	}
	start := func(ctx context.Context) {
		for _, h := range handlers {
			b.notify(ctx, h, e)
		}
	}
	if postgres.InTx(ctx) {
		return postgres.AfterCommit(ctx, start)
	}
	start(ctx)
	return nil
}

func (b *Bus) notify(ctx context.Context, h *handler, e Event) {
	dropped := func(reason string) {
		b.log.Warning(ctx, "events.notify", "notification dropped: "+reason, "event", h.event, "handler", h.name)
	}
	select {
	case b.notifying <- struct{}{}:
	default:
		dropped("too many running")
		return
	}
	if b.closed.Load() {
		<-b.notifying
		dropped("the service is stopping")
		return
	}
	go func() {
		defer func() { <-b.notifying }()
		// Only the trace of the caller: neither its cancellation nor its transaction.
		ctx := trace.ContextWithSpanContext(b.ctx, trace.SpanContextFromContext(ctx))
		ctx, span := b.tracer.Start(ctx, "notify "+h.name, trace.WithSpanKind(trace.SpanKindConsumer))
		defer span.End()
		if err := b.call(ctx, h, e, Delivery{ID: uuid.New(), Attempt: 1}); err != nil {
			span.SetStatus(codes.Error, describe(err))
			b.log.Error(ctx, "events.notify", "the handler failed", "event", h.event, "handler", h.name, "error_type", describe(err))
		}
	}()
}

// errPanic is a handler that panicked. The value is left out: it could quote the event.
var errPanic = errors.New("panic")

func (b *Bus) call(ctx context.Context, h *handler, e Event, d Delivery) (err error) {
	ctx, cancel := context.WithTimeout(ctx, handlerTimeout)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			err = errPanic
			b.log.Error(ctx, "events", "a handler panicked", "event", h.event, "handler", h.name, "stack", string(debug.Stack()))
		}
	}()
	return h.call(ctx, e, d)
}

// Stop takes no more events and waits for the handlers that are running. If ctx ends first
// it cancels them and returns an error: what was published is delivered again.
func (b *Bus) Stop(ctx context.Context) error {
	b.closed.Store(true)
	b.stopOnce.Do(func() { close(b.stopping) })
	defer b.cancel()
	if b.stopTicking != nil {
		b.stopTicking()
		b.ticking.Wait()
	}
	return errors.Join(idle(ctx, b.delivering), idle(ctx, b.notifying))
}

// idle waits until nobody has a slot. Then it gives them back: closed stops whoever takes one.
func idle(ctx context.Context, slots chan struct{}) error {
	for taken := range cap(slots) {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			for range taken {
				<-slots
			}
			return fmt.Errorf("events: some handlers did not end in time: %w", ctx.Err())
		}
	}
	for range cap(slots) {
		<-slots
	}
	return nil
}

func traceparent(ctx context.Context) *string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	if v := carrier["traceparent"]; v != "" {
		return &v
	}
	return nil
}
