CREATE TABLE users (
    id         UUID         PRIMARY KEY,
    name       VARCHAR(255) NOT NULL,
    email      VARCHAR(255) NOT NULL,
    age        INTEGER      NOT NULL,
    version    BIGINT       NOT NULL DEFAULT 0,
    account_id VARCHAR(64),
    CONSTRAINT uq_users_email UNIQUE (email),
    -- The unique constraint compares as stored: only one spelling of an email may get in.
    CONSTRAINT ck_users_email_normalized CHECK (email = lower(trim(email)))
);
