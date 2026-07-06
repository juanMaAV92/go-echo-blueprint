package tests

import (
	"context"
	"net/http"
	"testing"

	"github.com/juanMaAV92/go-echo-blueprint/internal/user"
	"github.com/juanMaAV92/go-echo-blueprint/tests/helpers"
	utilerrors "github.com/juanMaAV92/go-utils/v2/errors"
	echotest "github.com/juanMaAV92/go-utils/v2/testutil/echo"
	httptest "github.com/juanMaAV92/go-utils/v2/testutil/http"
)

// mockUserService is a hand-written double implementing user.Service.
type mockUserService struct {
	createFn func(context.Context, user.CreateUserRequest) (user.UserResponse, error)
	getFn    func(context.Context, string) (user.UserResponse, error)
	listFn   func(context.Context, int, int) (user.ListUsersResponse, error)
}

func (m *mockUserService) Create(ctx context.Context, req user.CreateUserRequest) (user.UserResponse, error) {
	return m.createFn(ctx, req)
}
func (m *mockUserService) GetByID(ctx context.Context, id string) (user.UserResponse, error) {
	return m.getFn(ctx, id)
}
func (m *mockUserService) List(ctx context.Context, page, limit int) (user.ListUsersResponse, error) {
	return m.listFn(ctx, page, limit)
}

func httpCodeOf(t *testing.T, err error) int {
	t.Helper()
	resp, ok := err.(*utilerrors.ErrorResponse)
	if !ok {
		t.Fatalf("expected *errors.ErrorResponse, got %T (%v)", err, err)
	}
	return resp.ErrorHTTPCode()
}

func TestUserHandler_Create_Success(t *testing.T) {
	srv := helpers.NewTestServer()
	h := user.NewHandler(&mockUserService{
		createFn: func(_ context.Context, req user.CreateUserRequest) (user.UserResponse, error) {
			return user.UserResponse{ID: "u-1", Name: req.Name, Email: req.Email}, nil
		},
	})

	tc := echotest.Case{
		Request:     echotest.Request{Method: http.MethodPost, Url: "/users"},
		RequestBody: user.CreateUserRequest{Name: "Ada", Email: "ada@example.com"},
	}
	ctx, rec := echotest.PrepareContext(srv.Echo, tc)

	if err := h.Create(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	httptest.AssertStatus(t, rec, http.StatusCreated)
	httptest.AssertJSONField(t, rec, "id", "u-1")
}

func TestUserHandler_Create_ValidationError(t *testing.T) {
	srv := helpers.NewTestServer()
	h := user.NewHandler(&mockUserService{}) // service must not be reached

	tc := echotest.Case{
		Request:     echotest.Request{Method: http.MethodPost, Url: "/users"},
		RequestBody: user.CreateUserRequest{Name: "", Email: "not-an-email"},
	}
	ctx, _ := echotest.PrepareContext(srv.Echo, tc)

	err := h.Create(ctx)
	if err == nil {
		t.Fatal("expected validation error, got nil")
	}
	if code := httpCodeOf(t, err); code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", code)
	}
}

func TestUserHandler_GetByID_NotFound(t *testing.T) {
	srv := helpers.NewTestServer()
	h := user.NewHandler(&mockUserService{
		getFn: func(_ context.Context, _ string) (user.UserResponse, error) {
			return user.UserResponse{}, utilerrors.ErrNotFound("user not found")
		},
	})

	tc := echotest.Case{
		Request: echotest.Request{
			Method:    http.MethodGet,
			Url:       "/users/:id",
			PathParam: []echotest.Param{{Name: "id", Value: "missing"}},
		},
	}
	ctx, _ := echotest.PrepareContext(srv.Echo, tc)

	err := h.GetByID(ctx)
	if code := httpCodeOf(t, err); code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", code)
	}
}

func TestUserHandler_List_OK(t *testing.T) {
	srv := helpers.NewTestServer()
	h := user.NewHandler(&mockUserService{
		listFn: func(_ context.Context, page, limit int) (user.ListUsersResponse, error) {
			return user.ListUsersResponse{
				Users: []user.UserResponse{{ID: "u-1"}},
				Page:  page, Limit: limit, Total: 1,
			}, nil
		},
	})

	tc := echotest.Case{
		Request: echotest.Request{
			Method:     http.MethodGet,
			Url:        "/users",
			QueryParam: []echotest.Param{{Name: "page", Value: "2"}, {Name: "limit", Value: "5"}},
		},
	}
	ctx, rec := echotest.PrepareContext(srv.Echo, tc)

	if err := h.List(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	httptest.AssertStatus(t, rec, http.StatusOK)
}
