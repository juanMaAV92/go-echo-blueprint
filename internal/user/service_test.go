package user

import (
	"context"
	"errors"
	"testing"

	"github.com/juanMaAV92/go-utils/v2/database/postgresql"
	utilerrors "github.com/juanMaAV92/go-utils/v2/errors"
	"github.com/juanMaAV92/go-utils/v2/logger"
)

// mockRepository is a hand-written test double — no mocking library needed.
// Each method delegates to a function field the test sets per case.
type mockRepository struct {
	createFn  func(ctx context.Context, u *User) error
	getByIDFn func(ctx context.Context, id string) (*User, error)
	listFn    func(ctx context.Context, page, limit int) ([]User, int64, error)
}

func (m *mockRepository) Create(ctx context.Context, u *User) error { return m.createFn(ctx, u) }
func (m *mockRepository) GetByID(ctx context.Context, id string) (*User, error) {
	return m.getByIDFn(ctx, id)
}
func (m *mockRepository) List(ctx context.Context, page, limit int) ([]User, int64, error) {
	return m.listFn(ctx, page, limit)
}

func testLogger() logger.Logger { return logger.New("test", "test") }

// assertHTTPCode fails the test unless err is an *ErrorResponse with the wanted code.
func assertHTTPCode(t *testing.T, err error, want int) {
	t.Helper()
	var resp *utilerrors.ErrorResponse
	if !errors.As(err, &resp) {
		t.Fatalf("expected *errors.ErrorResponse, got %T (%v)", err, err)
	}
	if resp.ErrorHTTPCode() != want {
		t.Fatalf("expected HTTP %d, got %d", want, resp.ErrorHTTPCode())
	}
}

func TestService_Create_Success(t *testing.T) {
	repo := &mockRepository{
		createFn: func(_ context.Context, u *User) error {
			if u.ID == "" {
				t.Fatal("service must generate an ID before persisting")
			}
			return nil
		},
	}
	svc := NewService(repo, testLogger())

	res, err := svc.Create(context.Background(), CreateUserRequest{Name: "Ada", Email: "ada@example.com"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ID == "" || res.Name != "Ada" || res.Email != "ada@example.com" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestService_Create_DuplicateEmail(t *testing.T) {
	repo := &mockRepository{
		createFn: func(_ context.Context, _ *User) error { return postgresql.ErrDuplicateRecord },
	}
	svc := NewService(repo, testLogger())

	_, err := svc.Create(context.Background(), CreateUserRequest{Name: "Ada", Email: "dup@example.com"})
	assertHTTPCode(t, err, 409)
}

func TestService_GetByID_NotFound(t *testing.T) {
	repo := &mockRepository{
		getByIDFn: func(_ context.Context, _ string) (*User, error) { return nil, nil },
	}
	svc := NewService(repo, testLogger())

	_, err := svc.GetByID(context.Background(), "missing")
	assertHTTPCode(t, err, 404)
}

func TestService_GetByID_Found(t *testing.T) {
	repo := &mockRepository{
		getByIDFn: func(_ context.Context, id string) (*User, error) {
			return &User{ID: id, Name: "Ada", Email: "ada@example.com"}, nil
		},
	}
	svc := NewService(repo, testLogger())

	res, err := svc.GetByID(context.Background(), "u-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.ID != "u-1" {
		t.Fatalf("unexpected response: %+v", res)
	}
}

func TestService_List_NormalizesPaging(t *testing.T) {
	cases := []struct {
		name                string
		inPage, inLimit     int
		wantPage, wantLimit int
	}{
		{"defaults when zero", 0, 0, defaultPage, defaultLimit},
		{"negative falls back", -5, -1, defaultPage, defaultLimit},
		{"limit capped", 2, 9999, 2, maxLimit},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPage, gotLimit int
			repo := &mockRepository{
				listFn: func(_ context.Context, page, limit int) ([]User, int64, error) {
					gotPage, gotLimit = page, limit
					return []User{}, 0, nil
				},
			}
			svc := NewService(repo, testLogger())

			res, err := svc.List(context.Background(), tc.inPage, tc.inLimit)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotPage != tc.wantPage || gotLimit != tc.wantLimit {
				t.Fatalf("repo got page=%d limit=%d, want page=%d limit=%d",
					gotPage, gotLimit, tc.wantPage, tc.wantLimit)
			}
			if res.Page != tc.wantPage || res.Limit != tc.wantLimit {
				t.Fatalf("response paging mismatch: %+v", res)
			}
		})
	}
}
