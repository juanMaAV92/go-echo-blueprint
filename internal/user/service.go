package user

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-utils/v2/database/postgresql"
	utilerrors "github.com/juanMaAV92/go-utils/v2/errors"
	"github.com/juanMaAV92/go-utils/v2/logger"
)

// Service holds the user business logic.
//
// It maps storage outcomes to HTTP-shaped errors (go-utils/errors) so handlers
// stay thin: a handler just calls the service and returns whatever it gets.
type Service interface {
	Create(ctx context.Context, req CreateUserRequest) (UserResponse, error)
	GetByID(ctx context.Context, id string) (UserResponse, error)
	List(ctx context.Context, page, limit int) (ListUsersResponse, error)
}

type service struct {
	repo   Repository
	logger logger.Logger
}

// NewService returns a Service backed by the given Repository.
func NewService(repo Repository, log logger.Logger) Service {
	return &service{repo: repo, logger: log}
}

func (s *service) Create(ctx context.Context, req CreateUserRequest) (UserResponse, error) {
	u := &User{
		ID:    uuid.NewString(),
		Name:  req.Name,
		Email: req.Email,
	}

	if err := s.repo.Create(ctx, u); err != nil {
		if errors.Is(err, postgresql.ErrDuplicateRecord) {
			return UserResponse{}, utilerrors.New(
				http.StatusConflict,
				"USER_ALREADY_EXISTS",
				[]string{"a user with this email already exists"},
			)
		}
		s.logger.Error(ctx, "user.create", "failed to persist user", "error", err)
		return UserResponse{}, utilerrors.ErrInternalServer()
	}

	return toUserResponse(u), nil
}

func (s *service) GetByID(ctx context.Context, id string) (UserResponse, error) {
	u, err := s.repo.GetByID(ctx, id)
	if err != nil {
		s.logger.Error(ctx, "user.get", "failed to fetch user", "error", err)
		return UserResponse{}, utilerrors.ErrInternalServer()
	}
	if u == nil {
		return UserResponse{}, utilerrors.ErrNotFound("user not found")
	}
	return toUserResponse(u), nil
}

func (s *service) List(ctx context.Context, page, limit int) (ListUsersResponse, error) {
	page, limit = normalizePaging(page, limit)

	users, total, err := s.repo.List(ctx, page, limit)
	if err != nil {
		s.logger.Error(ctx, "user.list", "failed to list users", "error", err)
		return ListUsersResponse{}, utilerrors.ErrInternalServer()
	}

	items := make([]UserResponse, 0, len(users))
	for i := range users {
		items = append(items, toUserResponse(&users[i]))
	}

	return ListUsersResponse{Users: items, Page: page, Limit: limit, Total: total}, nil
}

// normalizePaging clamps user-supplied paging to safe bounds.
func normalizePaging(page, limit int) (int, int) {
	if page < 1 {
		page = defaultPage
	}
	if limit < 1 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return page, limit
}
