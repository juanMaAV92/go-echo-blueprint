package events

import (
	"context"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/tracing"
	"github.com/juanMaAV92/go-utils/postgres"
)

// The times of the table are all from the clock of the database, so that instances whose
// clocks differ still agree.

// maxError is the size of last_error, in characters.
const maxError = 2000

// stored is a row that this instance has reserved for one attempt.
type stored struct {
	ID          uuid.UUID `db:"id"`
	Event       string    `db:"event"`
	Handler     string    `db:"handler"`
	Payload     []byte    `db:"payload"`
	Traceparent *string   `db:"traceparent"`
	Attempt     int       `db:"attempts"`
	Failed      bool      `db:"failed"` // it had no attempts left: it is not delivered
}

func (b *Bus) insert(ctx context.Context, event string, handlers []*handler, payload []byte, traceparent *string) error {
	ids, names := make([]uuid.UUID, len(handlers)), make([]string, len(handlers))
	for i, h := range handlers {
		ids[i], names[i] = uuid.New(), h.name
	}
	_, err := postgres.Exec(ctx, b.db, `
		INSERT INTO outbox (id, event, handler, payload, traceparent, status, attempts, next_attempt_at, created_at)
		SELECT new.id, $3, new.handler, $4::text::jsonb, $5, 'PENDING', 0, now(), now()
		FROM unnest($1::uuid[], $2::text[]) AS new (id, handler)`,
		ids, names, event, string(payload), traceparent)
	return err
}

// reserve takes up to limit rows, those due for longest. It counts the attempt and hides them
// until the reservation ends. The rows that another instance is reserving are skipped, not
// waited for.
//
// A row that already used all its attempts never got the result of the last one: the process
// died, or the delivery outlived its reservation. It becomes FAILED.
//
// ANY(ARRAY(...)) makes PostgreSQL look for the rows by id. With a join, and a limit it does not
// know when it plans, it can choose to read the whole table.
func (b *Bus) reserve(ctx context.Context, limit int) ([]stored, error) {
	return postgres.Many[stored](ctx, b.db, `
		UPDATE outbox
		SET status = CASE WHEN attempts >= $1 THEN 'FAILED' ELSE status END,
			last_error = CASE WHEN attempts >= $1 THEN 'the last attempt left no result' ELSE last_error END,
			attempts = CASE WHEN attempts >= $1 THEN attempts ELSE attempts + 1 END,
			next_attempt_at = now() + make_interval(secs => $2)
		WHERE id = ANY(ARRAY(
			SELECT id FROM outbox
			WHERE status = 'PENDING' AND next_attempt_at <= now()
			ORDER BY next_attempt_at
			LIMIT $3
			FOR UPDATE SKIP LOCKED
		))
		RETURNING id, event, handler, payload, traceparent, attempts, status = 'FAILED' AS failed`,
		maxAttempts, reservation.Seconds(), limit)
}

// result is how one attempt ended.
type result struct {
	row     *stored
	status  string  // SENT, FAILED, or PENDING to try again
	reason  *string // nil if it was delivered
	retryIn int     // seconds

	recorded bool // false if the row is no longer in that attempt: its reservation ended and someone else took it
	err      error
	done     chan struct{}
}

// record stores a result and waits for it. Those that arrive while others are being stored go
// together in the next statement: under load many share one commit, and a lone one never waits
// for company.
func (b *Bus) record(r *result) (recorded bool, err error) {
	r.done = make(chan struct{})
	b.resultsMu.Lock()
	b.results = append(b.results, r)
	first := !b.recording
	b.recording = true
	b.resultsMu.Unlock()
	if first {
		go b.recordAll()
	}
	<-r.done
	return r.recorded, r.err
}

func (b *Bus) recordAll() {
	for {
		b.resultsMu.Lock()
		batch := b.results
		b.results = nil
		b.recording = len(batch) > 0
		b.resultsMu.Unlock()
		if len(batch) == 0 {
			return
		}
		b.recordBatch(batch)
	}
}

func (b *Bus) recordBatch(batch []*result) {
	n := len(batch)
	ids, attempts, statuses := make([]uuid.UUID, n), make([]int, n), make([]string, n)
	reasons, waits := make([]*string, n), make([]int, n)
	for i, r := range batch {
		ids[i], attempts[i], statuses[i], reasons[i], waits[i] = r.row.ID, r.row.Attempt, r.status, r.reason, r.retryIn
	}
	// Not the context of the handlers: what they did is stored even if Stop cancelled them.
	ctx, cancel := context.WithTimeout(tracing.Unsampled(context.Background()), recordTimeout)
	defer cancel()
	type key struct {
		ID      uuid.UUID `db:"id"`
		Attempt int       `db:"attempts"`
	}
	stored, err := postgres.Many[key](ctx, b.db, `
		UPDATE outbox o
		SET status = r.status, last_error = left(r.reason, $6),
			sent_at = CASE WHEN r.status = 'SENT' THEN now() END,
			next_attempt_at = now() + make_interval(secs => r.wait)
		FROM unnest($1::uuid[], $2::int[], $3::text[], $4::text[], $5::int[]) AS r (id, attempt, status, reason, wait)
		WHERE o.id = r.id AND o.attempts = r.attempt AND o.status = 'PENDING'
		RETURNING o.id, o.attempts`,
		ids, attempts, statuses, reasons, waits, maxError)
	found := make(map[key]bool, len(stored))
	for _, k := range stored {
		found[k] = true
	}
	for _, r := range batch {
		r.recorded, r.err = found[key{r.row.ID, r.row.Attempt}], err
		close(r.done)
	}
}

func (b *Bus) deleteSent(ctx context.Context) (int64, error) {
	return postgres.Exec(ctx, b.db, `DELETE FROM outbox WHERE id IN (
		SELECT id FROM outbox WHERE status = 'SENT' AND sent_at < now() - make_interval(days => $1)
		ORDER BY sent_at LIMIT $2)`, retentionDays, cleanUpBatch)
}
