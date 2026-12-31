-- One row per published event and handler: each handler is delivered and retried on its own.
CREATE TABLE outbox (
    id              UUID         PRIMARY KEY,
    event           VARCHAR(100) NOT NULL,            -- Event.EventName()
    handler         VARCHAR(100) NOT NULL,            -- the name given to On
    payload         JSONB        NOT NULL,
    traceparent     VARCHAR(55),
    status          VARCHAR(10)  NOT NULL,            -- PENDING | SENT | FAILED
    attempts        INTEGER      NOT NULL,
    next_attempt_at TIMESTAMPTZ  NOT NULL,            -- while a relay delivers the row, the end of its reservation
    last_error      VARCHAR(2000),
    created_at      TIMESTAMPTZ  NOT NULL,
    sent_at         TIMESTAMPTZ
);
CREATE INDEX idx_outbox_pending ON outbox (next_attempt_at) WHERE status = 'PENDING';
-- For the retention cleanup, which runs every minute: without it, each run reads the whole table.
CREATE INDEX idx_outbox_sent ON outbox (sent_at) WHERE status = 'SENT';
