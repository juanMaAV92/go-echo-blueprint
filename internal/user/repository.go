package user

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-utils/pagination"
	"github.com/juanMaAV92/go-utils/postgres"
)

const columns = "id, name, email, age, version, account_id"

var table = postgres.NewTable[User]("users")

// Postgres is the Repository over PostgreSQL.
type Postgres struct{ db *postgres.DB }

// NewPostgres returns a Repository.
func NewPostgres(db *postgres.DB) *Postgres { return &Postgres{db} }

var _ Repository = (*Postgres)(nil)

// Insert adds a user.
func (p *Postgres) Insert(ctx context.Context, u User) error {
	return known(table.Insert(ctx, p.db, &u))
}

// Update checks the version and writes in one statement, so nobody can change it in between.
func (p *Postgres) Update(ctx context.Context, id uuid.UUID, c Changes, expected *int64) (User, error) {
	u, err := postgres.One[User](ctx, p.db, `
		UPDATE users SET name = $2, email = $3, age = $4, version = version + 1
		WHERE id = $1 AND ($5::bigint IS NULL OR version = $5)
		RETURNING `+columns, id, c.Name, c.Email, c.Age, expected)
	if !errors.Is(err, postgres.ErrNotFound) {
		return u, known(err)
	}
	current, err := p.Find(ctx, id)
	if err != nil {
		return User{}, err
	}
	return User{}, errVersionConflict(id, expected, current.Version)
}

// Find returns a user.
func (p *Postgres) Find(ctx context.Context, id uuid.UUID) (User, error) {
	u, err := postgres.One[User](ctx, p.db, "SELECT "+columns+" FROM users WHERE id = $1", id)
	if errors.Is(err, postgres.ErrNotFound) {
		return User{}, errNotFound(id.String())
	}
	return u, err
}

// List returns a page, always in the same order.
func (p *Postgres) List(ctx context.Context, params pagination.Params) (pagination.Page[User], error) {
	return postgres.Paginate[User](ctx, p.db, postgres.NewFilter().OrderBy("id").Page(params), "SELECT "+columns+" FROM users")
}

// LinkAccount only writes if there is no account: of two requests at once, one wins.
func (p *Postgres) LinkAccount(ctx context.Context, id uuid.UUID, accountID string) (bool, error) {
	n, err := postgres.Exec(ctx, p.db,
		"UPDATE users SET account_id = $2, version = version + 1 WHERE id = $1 AND account_id IS NULL", id, accountID)
	return n == 1, err
}

// UnlinkAccount leaves alone an account that another request linked.
func (p *Postgres) UnlinkAccount(ctx context.Context, id uuid.UUID, accountID string) error {
	_, err := postgres.Exec(ctx, p.db,
		"UPDATE users SET account_id = NULL, version = version + 1 WHERE id = $1 AND account_id = $2", id, accountID)
	return err
}

// known turns the rejections of the database that have a meaning into errors of the domain.
// Asking first whether an email is free would leave a gap between the question and the write.
func known(err error) error {
	if pgErr, ok := errors.AsType[*postgres.Error](err); ok && pgErr.Constraint == "uq_users_email" {
		return errEmailTaken(err)
	}
	return err
}
