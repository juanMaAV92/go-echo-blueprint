package events_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/apptest"
	"github.com/juanMaAV92/go-blueprint/internal/events"
	"github.com/juanMaAV92/go-utils/postgres"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type created struct {
	Email string `json:"email"`
}

func (created) EventName() string { return "thing.created" }

type orphan struct{}

func (orphan) EventName() string { return "orphan" }

type row struct {
	ID        uuid.UUID `db:"id"`
	Handler   string    `db:"handler"`
	Status    string    `db:"status"`
	Attempts  int       `db:"attempts"`
	WaitS     float64   `db:"wait_s"`
	LastError *string   `db:"last_error"`
}

type suite struct {
	*testing.T
	*events.Bus
	db  *postgres.DB
	log *apptest.Log
}

func start(t *testing.T) *suite {
	t.Helper()
	e := apptest.New(t, nil)
	log := &apptest.Log{}
	return &suite{t, events.NewBus(e.DB, log), e.DB, log}
}

func (s *suite) publish(evs ...events.Event) {
	s.Helper()
	err := s.db.Tx(s.Context(), func(ctx context.Context) error {
		for _, e := range evs {
			if err := s.Publish(ctx, e); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.Fatal(err)
	}
}

func (s *suite) rows() []row {
	s.Helper()
	rows, err := postgres.Many[row](s.Context(), s.db, `SELECT id, handler, status, attempts, last_error,
		extract(epoch FROM next_attempt_at - now())::float8 AS wait_s FROM outbox ORDER BY handler`)
	if err != nil {
		s.Fatal(err)
	}
	return rows
}

func (s *suite) exec(sql string, args ...any) {
	s.Helper()
	if _, err := postgres.Exec(s.Context(), s.db, sql, args...); err != nil {
		s.Fatal(err)
	}
}

func (s *suite) allDue() {
	s.exec("UPDATE outbox SET next_attempt_at = now() WHERE status = 'PENDING'")
}

func (s *suite) deliver(want int) {
	s.Helper()
	if n := s.RunOnce(s.Context()); n != want {
		s.Errorf("delivered %d, want %d\n%s", n, want, s.log.Text(""))
	}
}

func nothing(context.Context, created, events.Delivery) error { return nil }

func TestPublish(t *testing.T) {
	s := start(t)
	events.On(s.Bus, "a", nothing)
	events.On(s.Bus, "b", nothing)
	if err := s.Publish(t.Context(), created{}); err == nil {
		t.Error("outside a transaction it must fail")
	}
	rollback := errors.New("rollback")
	err := s.db.Tx(t.Context(), func(ctx context.Context) error {
		if err := s.Publish(ctx, created{}); err != nil {
			t.Error(err)
		}
		return rollback
	})
	if !errors.Is(err, rollback) || len(s.rows()) != 0 {
		t.Errorf("a rollback leaves nothing: %v, %v", err, s.rows())
	}
	if err := s.db.Tx(t.Context(), func(ctx context.Context) error { return s.Publish(ctx, orphan{}) }); err == nil {
		t.Error("an event without handlers must fail")
	}
	s.publish(created{})
	if rows := s.rows(); len(rows) != 2 || rows[0].Handler != "a" || rows[1].Handler != "b" || rows[0].Status != "PENDING" {
		t.Errorf("got %+v", rows)
	}
}

func TestOn_BadName(t *testing.T) {
	s := start(t)
	events.On(s.Bus, "a", nothing)
	for _, name := range []string{"a", "", strings.Repeat("x", 101)} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%q must panic", name)
				}
			}()
			events.On(s.Bus, name, nothing)
		}()
	}
}

func TestDeliver_RetriesEachHandlerOnItsOwn(t *testing.T) {
	s := start(t)
	var seen []events.Delivery
	var good int
	events.On(s.Bus, "bad", func(_ context.Context, e created, d events.Delivery) error {
		seen = append(seen, d)
		if len(seen) < 3 {
			return fmt.Errorf("mail to %s failed", e.Email)
		}
		return nil
	})
	events.On(s.Bus, "good", func(_ context.Context, e created, _ events.Delivery) error {
		if e.Email != "ada@x.com" {
			t.Errorf("got %+v", e)
		}
		good++
		return nil
	})
	s.publish(created{"ada@x.com"})
	s.deliver(2)
	rows := s.rows()
	if rows[0].Status != "PENDING" || rows[0].WaitS < 1 || rows[0].WaitS > 2 || rows[1].Status != "SENT" {
		t.Errorf("got %+v", rows)
	}
	if e := rows[0].LastError; e == nil || *e == "" || strings.Contains(*e, "ada") {
		t.Errorf("last_error has the type and never the message: %v", e)
	}
	s.deliver(0) // not due yet
	s.allDue()
	s.deliver(1)
	s.allDue()
	s.deliver(1)
	if len(seen) != 3 || seen[0].ID != seen[2].ID || seen[0].Attempt != 1 || seen[2].Attempt != 3 || good != 1 {
		t.Errorf("got %+v, good %d", seen, good)
	}
	if rows := s.rows(); rows[0].Status != "SENT" || rows[0].LastError != nil {
		t.Errorf("got %+v", rows)
	}
	if text := s.log.Text("ada"); text != "" {
		t.Errorf("personal data in the log: %s", text)
	}
}

func TestDeliver_LastAttempt(t *testing.T) {
	s := start(t)
	events.On(s.Bus, "bad", func(context.Context, created, events.Delivery) error { panic("ada@x.com") })
	s.publish(created{})
	s.exec("UPDATE outbox SET attempts = 8")
	s.deliver(1)
	if r := s.rows()[0]; r.Status != "PENDING" || r.WaitS < 299 || r.WaitS > 300 {
		t.Errorf("a panic is a failure, and the wait has a limit: got %+v", r)
	}
	s.allDue()
	s.deliver(1)
	if r := s.rows()[0]; r.Status != "FAILED" || r.Attempts != 10 {
		t.Errorf("got %+v", r)
	}
	if s.log.Text("no attempts left") == "" || s.log.Text("ada") != "" {
		t.Errorf("got log %s", s.log.Text(""))
	}
	s.deliver(0)
}

func TestDeliver_UnknownOrUnreadable(t *testing.T) {
	s := start(t)
	events.On(s.Bus, "h", func(context.Context, created, events.Delivery) error { t.Error("must not run"); return nil })
	insert := `INSERT INTO outbox (id, event, handler, payload, status, attempts, next_attempt_at, created_at)
		VALUES (gen_random_uuid(), $1, $2, $3::jsonb, 'PENDING', 0, now(), now())`
	s.exec(insert, "thing.created", "removed", "{}")
	s.exec(insert, "another.event", "h", "{}")
	s.exec(insert, "thing.created", "h", `{"email":5}`)
	s.deliver(3)
	for _, r := range s.rows() { // another instance may know them
		if r.Status != "PENDING" || r.Attempts != 1 || r.LastError == nil {
			t.Errorf("got %+v", r)
		}
	}
}

// The process that had the row died, or was too slow.
func TestDeliver_ReservationEnds(t *testing.T) {
	s := start(t)
	other := events.NewBus(s.db, s.log)
	var calls int
	events.On(other, "h", func(context.Context, created, events.Delivery) error { calls++; return nil })
	events.On(s.Bus, "h", func(_ context.Context, _ created, d events.Delivery) error {
		calls++
		if other.RunOnce(s.Context()) != 0 {
			t.Error("a reserved row must not be taken")
		}
		s.allDue()
		if other.RunOnce(s.Context()) != 1 {
			t.Error("a row is taken when its reservation ends")
		}
		return errors.New("late")
	})
	s.publish(created{})
	s.deliver(1)
	if r := s.rows()[0]; calls != 2 || r.Status != "SENT" || r.Attempts != 2 || s.log.Text("late result") == "" {
		t.Errorf("the late result must be ignored: %d calls, %+v\n%s", calls, r, s.log.Text(""))
	}
	s.exec("UPDATE outbox SET status = 'PENDING', attempts = 10, next_attempt_at = now()")
	s.deliver(1)
	if r := s.rows()[0]; calls != 2 || r.Status != "FAILED" {
		t.Errorf("without attempts left it is not delivered: %+v", r)
	}
}

func TestStart_SeveralInstances(t *testing.T) {
	s := start(t)
	var mu sync.Mutex
	times := map[uuid.UUID]int{}
	buses := []*events.Bus{s.Bus, events.NewBus(s.db, s.log), events.NewBus(s.db, s.log)}
	for _, b := range buses {
		events.On(b, "h", func(_ context.Context, _ created, d events.Delivery) error {
			mu.Lock()
			defer mu.Unlock()
			times[d.ID]++
			return nil
		})
	}
	evs := make([]events.Event, 200)
	for i := range evs {
		evs[i] = created{}
	}
	s.publish(evs...)
	for _, b := range buses {
		b.Start()
	}
	waitFor(t, func() bool {
		n, err := postgres.Count(t.Context(), s.db, "SELECT count(*) FROM outbox WHERE status = 'SENT'")
		return err == nil && n == 200
	})
	for _, b := range buses {
		if err := b.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	}
	for id, n := range times {
		if n != 1 {
			t.Errorf("%s was delivered %d times", id, n)
		}
	}
}

// Each event has its own result, although they are reserved and stored together.
func TestDeliver_TogetherWithTheirOwnResults(t *testing.T) {
	s := start(t)
	var running, most atomic.Int32
	var once sync.Once
	full := make(chan struct{})
	events.On(s.Bus, "h", func(ctx context.Context, e created, _ events.Delivery) error {
		n := running.Add(1)
		defer running.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		if n == 50 {
			once.Do(func() { close(full) })
		}
		select {
		case <-full:
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			t.Error("fewer than 50 at a time")
		}
		if e.Email == "bad" {
			return errors.New("no")
		}
		return nil
	})
	evs := make([]events.Event, 120)
	for i := range evs {
		evs[i] = created{"good"}
		if i%3 == 0 {
			evs[i] = created{"bad"}
		}
	}
	s.publish(evs...)
	s.deliver(120)
	if most.Load() != 50 {
		t.Errorf("%d at a time, want 50", most.Load())
	}
	sent, retried := 0, 0
	for _, r := range s.rows() {
		switch {
		case r.Attempts != 1:
			t.Errorf("got %+v", r)
		case r.Status == "SENT" && r.LastError == nil:
			sent++
		case r.Status == "PENDING" && r.LastError != nil && r.WaitS > 0 && r.WaitS <= 2:
			retried++
		}
	}
	if sent != 80 || retried != 40 {
		t.Errorf("sent %d, to be retried %d", sent, retried)
	}
}

// One that hangs holds its slot and nothing else.
func TestStart_HungHandler(t *testing.T) {
	s := start(t)
	hung, release := make(chan struct{}), make(chan struct{})
	events.On(s.Bus, "h", func(_ context.Context, e created, _ events.Delivery) error {
		if e.Email == "hung" {
			close(hung)
			<-release
		}
		return nil
	})
	s.publish(created{"hung"})
	s.Start()
	<-hung
	evs := make([]events.Event, 130)
	for i := range evs {
		evs[i] = created{}
	}
	s.publish(evs...)
	waitFor(t, func() bool {
		n, err := postgres.Count(t.Context(), s.db, "SELECT count(*) FROM outbox WHERE status = 'SENT'")
		return err == nil && n == 130
	})
	close(release)
	if err := s.Stop(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestStop(t *testing.T) {
	s := start(t)
	started, release := make(chan struct{}, 60), make(chan struct{})
	var ended atomic.Int32
	events.On(s.Bus, "slow", func(context.Context, created, events.Delivery) error {
		started <- struct{}{}
		<-release
		ended.Add(1)
		return nil
	})
	evs := make([]events.Event, 60)
	for i := range evs {
		evs[i] = created{}
	}
	s.publish(evs...)
	s.Start()
	for range 50 {
		<-started
	}
	time.AfterFunc(50*time.Millisecond, func() { close(release) })
	if err := s.Stop(t.Context()); err != nil {
		t.Error(err)
	}
	sent, waiting := 0, 0
	for _, r := range s.rows() {
		switch {
		case r.Status == "SENT":
			sent++
		case r.Status == "PENDING" && r.Attempts == 0:
			waiting++
		}
	}
	if ended.Load() != 50 || sent != 50 || waiting != 10 {
		t.Errorf("ended %d, sent %d, waiting %d: the rest must spend no attempt", ended.Load(), sent, waiting)
	}
	s.publish(created{}) // a request in progress can still publish
	s.deliver(0)
}

func TestStop_TooSlow(t *testing.T) {
	s := start(t)
	started := make(chan struct{})
	cancelled := make(chan struct{})
	events.On(s.Bus, "stuck", func(ctx context.Context, _ created, _ events.Delivery) error {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	s.publish(created{})
	s.Start()
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := s.Stop(ctx); err == nil {
		t.Error("want an error")
	}
	<-cancelled
}

func TestNotify(t *testing.T) {
	s := start(t)
	got := make(chan string, 10)
	events.On(s.Bus, "h", func(ctx context.Context, e created, _ events.Delivery) error {
		if postgres.InTx(ctx) {
			t.Error("the handler must not see the transaction")
		}
		got <- e.Email
		return nil
	})
	if err := s.Notify(t.Context(), created{"direct"}); err != nil {
		t.Fatal(err)
	}
	if e := <-got; e != "direct" {
		t.Errorf("got %s", e)
	}
	_ = s.db.Tx(t.Context(), func(ctx context.Context) error {
		if err := s.Notify(ctx, created{"rolled back"}); err != nil {
			t.Error(err)
		}
		return errors.New("rollback")
	})
	err := s.db.Tx(t.Context(), func(ctx context.Context) error {
		err := s.db.Tx(ctx, func(ctx context.Context) error { return s.Notify(ctx, created{"committed"}) })
		select {
		case e := <-got:
			t.Errorf("%s ran before the commit", e)
		case <-time.After(30 * time.Millisecond):
		}
		return err
	})
	if e := <-got; err != nil || e != "committed" {
		t.Errorf("got %s, %v", e, err)
	}
	if err := s.Notify(t.Context(), orphan{}); err == nil {
		t.Error("an event without handlers must fail")
	}
}

func TestNotify_LimitAndStop(t *testing.T) {
	s := start(t)
	release := make(chan struct{})
	var ran atomic.Int32
	events.On(s.Bus, "h", func(context.Context, created, events.Delivery) error {
		ran.Add(1)
		<-release
		return errors.New("to ada@x.com")
	})
	for range 103 {
		if err := s.Notify(t.Context(), created{}); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(s.log.Text("dropped"), "\n") + 1; n != 3 {
		t.Errorf("got %d warnings", n)
	}
	time.AfterFunc(20*time.Millisecond, func() { close(release) })
	if err := s.Stop(t.Context()); err != nil || ran.Load() != 100 {
		t.Errorf("got %v, %d", err, ran.Load())
	}
	_ = s.Notify(t.Context(), created{})
	if ran.Load() != 100 || s.log.Text("ada") != "" {
		t.Errorf("after Stop nothing runs: %d", ran.Load())
	}
}

func TestTraces(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	oldTP, oldProp := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.AlwaysSample())), sdktrace.WithSpanProcessor(rec)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTracerProvider(oldTP); otel.SetTextMapPropagator(oldProp) })
	s := start(t)
	events.On(s.Bus, "h", nothing)
	ctx, request := otel.Tracer("t").Start(t.Context(), "request")
	if err := s.db.Tx(ctx, func(ctx context.Context) error { return s.Publish(ctx, created{}) }); err != nil {
		t.Fatal(err)
	}
	request.End()
	before := len(rec.Ended())
	s.RunOnce(context.Background())
	s.RunOnce(context.Background()) // nothing due
	found := false
	for _, span := range rec.Ended()[before:] {
		if span.SpanContext().TraceID() != request.SpanContext().TraceID() {
			t.Errorf("%s started a trace of its own", span.Name())
		}
		found = found || span.Name() == "outbox h"
	}
	if !found {
		t.Error("the delivery must continue the trace of the request")
	}
}

func TestCleanUp(t *testing.T) {
	s := start(t)
	insert := `INSERT INTO outbox (id, event, handler, payload, status, attempts, next_attempt_at, created_at, sent_at)
		SELECT gen_random_uuid(), 'e', 'h', '{}', $1, 1, now(), now(), now() - make_interval(days => $2) FROM generate_series(1, $3::int)`
	s.exec(insert, "SENT", 8, 1005)
	s.exec(insert, "SENT", 6, 1)
	s.exec(insert, "FAILED", 30, 1)
	s.CleanUp(t.Context())
	if n := len(s.rows()); n != 7 {
		t.Errorf("one run deletes 1000: %d left", n)
	}
	s.CleanUp(t.Context())
	if n := len(s.rows()); n != 2 {
		t.Errorf("the recent and the failed ones stay: %d left", n)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("it did not happen")
		}
	}
}
