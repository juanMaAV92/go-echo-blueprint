package events

import (
	"context"
	"errors"

	"github.com/google/uuid"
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

// reserve takes the row that has been due for longest, or returns nil. It counts the attempt
// and hides the row until the reservation ends. The rows that another instance is reserving
// are skipped, not waited for.
//
// A row that already used all its attempts never got the result of the last one: the process
// died, or the delivery outlived its reservation. It becomes FAILED.
func (b *Bus) reserve(ctx context.Context) (*stored, error) {
	row, err := postgres.One[stored](ctx, b.db, `
		WITH due AS MATERIALIZED (
			SELECT id FROM outbox
			WHERE status = 'PENDING' AND next_attempt_at <= now()
			ORDER BY next_attempt_at
			LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE outbox o
		SET status = CASE WHEN o.attempts >= $1 THEN 'FAILED' ELSE o.status END,
			last_error = CASE WHEN o.attempts >= $1 THEN 'the last attempt left no result' ELSE o.last_error END,
			attempts = CASE WHEN o.attempts >= $1 THEN o.attempts ELSE o.attempts + 1 END,
			next_attempt_at = now() + make_interval(secs => $2)
		FROM due
		WHERE o.id = due.id
		RETURNING o.id, o.event, o.handler, o.payload, o.traceparent, o.attempts, o.status = 'FAILED' AS failed`,
		maxAttempts, reservation.Seconds())
	if errors.Is(err, postgres.ErrNotFound) {
		return nil, nil
	}
	return &row, err
}

// markSent returns false if the row is no longer in that attempt: its reservation ended and
// someone else took it.
func (b *Bus) markSent(ctx context.Context, row *stored) (bool, error) {
	n, err := postgres.Exec(ctx, b.db, `UPDATE outbox SET status = 'SENT', sent_at = now(), last_error = NULL
		WHERE id = $1 AND attempts = $2 AND status = 'PENDING'`, row.ID, row.Attempt)
	return n == 1, err
}

// markFailed leaves the row due after some seconds, or FAILED if final. It returns the same
// as markSent.
func (b *Bus) markFailed(ctx context.Context, row *stored, reason string, retryIn int, final bool) (bool, error) {
	n, err := postgres.Exec(ctx, b.db, `UPDATE outbox SET status = CASE WHEN $3 THEN 'FAILED' ELSE 'PENDING' END,
			last_error = left($4, $5), next_attempt_at = now() + make_interval(secs => $6)
		WHERE id = $1 AND attempts = $2 AND status = 'PENDING'`, row.ID, row.Attempt, final, reason, maxError, float64(retryIn))
	return n == 1, err
}

func (b *Bus) deleteSent(ctx context.Context) (int64, error) {
	return postgres.Exec(ctx, b.db, `DELETE FROM outbox WHERE id IN (
		SELECT id FROM outbox WHERE status = 'SENT' AND sent_at < now() - make_interval(days => $1)
		ORDER BY sent_at LIMIT $2)`, retentionDays, cleanUpBatch)
}
