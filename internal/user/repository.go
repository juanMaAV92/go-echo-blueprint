package user

import (
	"context"

	"github.com/juanMaAV92/go-utils/v2/database/postgresql"
	"github.com/juanMaAV92/go-utils/v2/logger"
)

const (
	defaultPage  = 1
	defaultLimit = 10
	maxLimit     = 100
)

// Repository is the persistence port for users.
//
// It is an interface on purpose: the service depends on this contract, not on
// PostgreSQL. Swapping the storage (or mocking it in tests) means providing a
// different implementation — nothing above this layer changes.
type Repository interface {
	Create(ctx context.Context, u *User) error
	// GetByID returns the user, or (nil, nil) when no row matches.
	GetByID(ctx context.Context, id string) (*User, error)
	// List returns a page of users plus the total count, newest first.
	List(ctx context.Context, page, limit int) ([]User, int64, error)
}

// postgresRepository is the PostgreSQL adapter backed by go-utils/database.
type postgresRepository struct {
	db     postgresql.Database
	logger logger.Logger
}

// NewPostgresRepository returns a Repository backed by PostgreSQL.
func NewPostgresRepository(db postgresql.Database, log logger.Logger) Repository {
	return &postgresRepository{db: db, logger: log}
}

func (r *postgresRepository) Create(ctx context.Context, u *User) error {
	_, err := r.db.Create(ctx, u)
	return err
}

func (r *postgresRepository) GetByID(ctx context.Context, id string) (*User, error) {
	var u User
	found, err := r.db.Find(ctx, &u, nil, "id = ?", id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, nil
	}
	return &u, nil
}

func (r *postgresRepository) List(ctx context.Context, page, limit int) ([]User, int64, error) {
	opts := &postgresql.QueryOptions{
		Pagination: &postgresql.PaginationOptions{Page: page, Limit: limit},
		OrderBy:    "created_at DESC",
	}

	var users []User
	if _, err := r.db.FindMany(ctx, &users, opts, nil); err != nil {
		return nil, 0, err
	}

	total, err := r.db.Count(ctx, &User{}, nil, nil)
	if err != nil {
		return nil, 0, err
	}

	return users, total, nil
}
