package user

import (
	"context"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-utils/pagination"
)

// Repository stores the users. Its methods take part in the transaction of ctx, if any.
type Repository interface {
	// Insert fails with USER_EMAIL_TAKEN if another user has the email.
	Insert(ctx context.Context, u User) error
	// Update changes a user and increases its version. It fails with USER_NOT_FOUND,
	// USER_EMAIL_TAKEN or, if expected is not nil nor the current version,
	// USER_VERSION_CONFLICT.
	Update(ctx context.Context, id uuid.UUID, c Changes, expected *int64) (User, error)
	// Find fails with USER_NOT_FOUND.
	Find(ctx context.Context, id uuid.UUID) (User, error)
	List(ctx context.Context, p pagination.Params) (pagination.Page[User], error)
}

// Deps is what the service needs from the outside.
type Deps struct {
	Users Repository
	// Tx runs fn in a transaction: it is committed if fn returns nil.
	Tx func(ctx context.Context, fn func(ctx context.Context) error) error
}

// Service has the operations on users.
type Service struct{ Deps }

// NewService returns a Service.
func NewService(d Deps) *Service { return &Service{d} }

// Create stores a new user.
func (s *Service) Create(ctx context.Context, c Changes) (User, error) {
	c, err := c.clean()
	if err != nil {
		return User{}, err
	}
	u := User{ID: uuid.New(), Name: c.Name, Email: c.Email, Age: c.Age}
	return u, s.Tx(ctx, func(ctx context.Context) error { return s.Users.Insert(ctx, u) })
}

// Update changes a user. With expected it fails if someone else changed it after that version.
func (s *Service) Update(ctx context.Context, id uuid.UUID, c Changes, expected *int64) (u User, err error) {
	c, err = c.clean()
	if err != nil {
		return User{}, err
	}
	err = s.Tx(ctx, func(ctx context.Context) error {
		u, err = s.Users.Update(ctx, id, c, expected)
		return err
	})
	return u, err
}

// Get returns a user.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (User, error) { return s.Users.Find(ctx, id) }

// List returns a page of users.
func (s *Service) List(ctx context.Context, p pagination.Params) (pagination.Page[User], error) {
	return s.Users.List(ctx, p)
}
