package user_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/apptest"
	"github.com/juanMaAV92/go-utils/postgres"
)

func create(t testing.TB, e *apptest.Env, email string) string {
	t.Helper()
	r := e.Do(t, "POST", "/users", fmt.Sprintf(`{"name":"Ada","email":%q,"age":30}`, email))
	if r.Code != 201 {
		t.Fatalf("create: got %d %s", r.Code, r.Body)
	}
	return r.JSON["id"].(string)
}

func wantError(t testing.TB, r apptest.Response, status int, code string, messages ...string) {
	t.Helper()
	if r.Code != status || r.ErrorCode() != code {
		t.Errorf("got %d %s, want %d %s", r.Code, r.Body, status, code)
	}
	if len(messages) > 0 {
		if got := fmt.Sprint(r.JSON["messages"]); got != fmt.Sprint(messages) {
			t.Errorf("got messages %s, want %s", got, messages)
		}
	}
}

func TestCreate(t *testing.T) {
	e := apptest.New(t, nil)
	r := e.Do(t, "POST", "/users", `{"name":"Ada","email":"  Ada@Example.com ","age":30}`)
	id, _ := r.JSON["id"].(string)
	want := map[string]any{"id": id, "name": "Ada", "email": "ada@example.com", "version": 0.0, "account_id": nil}
	if r.Code != 201 || uuid.Validate(id) != nil || !reflect.DeepEqual(r.JSON, want) {
		t.Errorf("got %d %s", r.Code, r.Body)
	}
	if got := e.Do(t, "GET", "/users/"+id, ""); got.Code != 200 || !reflect.DeepEqual(got.JSON, want) {
		t.Errorf("got %d %s", got.Code, got.Body)
	}
}

func TestCreate_Invalid(t *testing.T) {
	e := apptest.New(t, nil)
	all := []string{"Name is required", "Invalid email format", "User must be at least 18 years old"}
	wantError(t, e.Do(t, "POST", "/users", `{"name":" ","email":"bad","age":17}`), 400, "VALIDATION_FAILED", all...)
	wantError(t, e.Do(t, "POST", "/users", `{}`), 400, "VALIDATION_FAILED", all...)
	wantError(t, e.Do(t, "POST", "/users", `{"name":"A","email":"a@x.com","age":"30"}`), 400, "INVALID_REQUEST_BODY")
	wantError(t, e.Do(t, "POST", "/users", `{"name":"A","email":"a@x.com","age":3000000000}`), 400, "INVALID_REQUEST_BODY")
	long := strings.Repeat("ñ", 256)
	wantError(t, e.Do(t, "POST", "/users", fmt.Sprintf(`{"name":%q,"email":"%s@x.com","age":30}`, long, long)), 400, "VALIDATION_FAILED",
		"Name must have at most 255 characters", "Email must have at most 255 characters")
	wantError(t, e.Do(t, "POST", "/users", `{"name":"a\u0000b","email":"a\u0000@x.com","age":30}`), 400, "VALIDATION_FAILED",
		"Name has characters that are not allowed", "Email has characters that are not allowed")
	if r := e.Do(t, "POST", "/users", fmt.Sprintf(`{"name":%q,"email":"a@x.com","age":18}`, long[:510])); r.Code != 201 {
		t.Errorf("255 characters fit: got %d %s", r.Code, r.Body)
	}
}

func TestCreate_EmailTaken(t *testing.T) {
	e := apptest.New(t, nil)
	create(t, e, "ada@example.com")
	r := e.Do(t, "POST", "/users", `{"name":"Other","email":" ADA@example.com","age":30}`)
	wantError(t, r, 409, "USER_EMAIL_TAKEN", "That email is already in use")
	if all := e.Log.Text("") + r.Body.String(); strings.Contains(strings.ToLower(all), "ada@") {
		t.Errorf("the email leaked: %s", all)
	}
}

func TestCreate_TenAtOnce(t *testing.T) {
	e := apptest.New(t, nil)
	var created, taken atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			switch r := e.Do(t, "POST", "/users", `{"name":"Ada","email":"ada@example.com","age":30}`); r.ErrorCode() {
			case "":
				created.Add(1)
			case "USER_EMAIL_TAKEN":
				taken.Add(1)
			default:
				t.Errorf("got %d %s", r.Code, r.Body)
			}
		})
	}
	wg.Wait()
	if created.Load() != 1 || taken.Load() != 9 {
		t.Errorf("created %d, taken %d", created.Load(), taken.Load())
	}
}

func TestNotFound(t *testing.T) {
	e := apptest.New(t, nil)
	existing := create(t, e, "ada@x.com")
	// Only the usual way to write a UUID, as in the services in other languages.
	for _, id := range []string{uuid.NewString(), "not-a-uuid", strings.ReplaceAll(existing, "-", ""), "urn:uuid:" + existing} {
		wantError(t, e.Do(t, "GET", "/users/"+id, ""), 404, "USER_NOT_FOUND", "User "+id+" not found")
		wantError(t, e.Do(t, "PUT", "/users/"+id, `{"name":"A","email":"a@x.com","age":30}`), 404, "USER_NOT_FOUND")
	}
}

func TestList(t *testing.T) {
	e := apptest.New(t, nil)
	if r := e.Do(t, "GET", "/users", ""); r.Body.String() != `{"data":[],"meta":{"total":0,"page":1,"limit":10,"last_page":1}}`+"\n" && !strings.Contains(r.Body.String(), `"data":[]`) {
		t.Errorf("empty: got %s", r.Body)
	}
	for i := range 5 {
		create(t, e, fmt.Sprintf("u%d@x.com", i))
	}
	seen := map[string]bool{}
	for page := 1; page <= 3; page++ {
		r := e.Do(t, "GET", fmt.Sprintf("/users?page=%d&limit=2", page), "")
		var got struct {
			Data []struct{ ID, Email string }
			Meta struct{ Total, Page, Limit int }
		}
		if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || got.Meta.Total != 5 || got.Meta.Page != page || got.Meta.Limit != 2 {
			t.Fatalf("got %s, %v", r.Body, err)
		}
		for _, u := range got.Data {
			seen[u.ID] = true
		}
	}
	if len(seen) != 5 {
		t.Errorf("got %d different users", len(seen))
	}
	for _, q := range []string{"page=0", "limit=1000", "page=x"} {
		wantError(t, e.Do(t, "GET", "/users?"+q, ""), 400, "VALIDATION_FAILED")
	}
}

func TestUpdate(t *testing.T) {
	e := apptest.New(t, nil)
	id := create(t, e, "ada@example.com")
	create(t, e, "taken@example.com")
	put := func(body string) apptest.Response { return e.Do(t, "PUT", "/users/"+id, body) }

	if r := put(`{"name":"B","email":"ADA@example.com","age":31}`); r.Code != 200 || r.JSON["version"] != 1.0 || r.JSON["name"] != "B" {
		t.Errorf("without version: got %d %s", r.Code, r.Body)
	}
	if r := put(`{"name":"C","email":"c@example.com","age":31,"version":1}`); r.Code != 200 || r.JSON["version"] != 2.0 {
		t.Errorf("current version: got %d %s", r.Code, r.Body)
	}
	r := put(`{"name":"D","email":"d@example.com","age":31,"version":1}`)
	wantError(t, r, 409, "USER_VERSION_CONFLICT", "User "+id+" was modified by someone else; reload and try again")
	if want := map[string]any{"user_id": id, "expected_version": 1.0, "current_version": 2.0}; !reflect.DeepEqual(r.JSON["details"], want) {
		t.Errorf("got details %v", r.JSON["details"])
	}
	wantError(t, put(`{"name":"D","email":"taken@example.com","age":31}`), 409, "USER_EMAIL_TAKEN")
	wantError(t, put(`{"name":"","email":"d@example.com","age":31,"version":1}`), 400, "VALIDATION_FAILED")
	wantError(t, put(`{"name":"D","email":"d@example.com","age":31,"version":"x"}`), 400, "INVALID_REQUEST_BODY")
	if r := e.Do(t, "GET", "/users/"+id, ""); r.JSON["name"] != "C" || r.JSON["version"] != 2.0 {
		t.Errorf("a rejected edit changed something: %s", r.Body)
	}
}

func TestUpdate_Concurrent(t *testing.T) {
	e := apptest.New(t, nil)
	id := create(t, e, "ada@example.com")
	var saved, conflicts atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			r := e.Do(t, "PUT", "/users/"+id, fmt.Sprintf(`{"name":"N%d","email":"ada@example.com","age":30,"version":0}`, i))
			switch r.ErrorCode() {
			case "":
				saved.Add(1)
			case "USER_VERSION_CONFLICT":
				conflicts.Add(1)
			default:
				t.Errorf("got %d %s", r.Code, r.Body)
			}
		})
	}
	wg.Wait()
	if saved.Load() != 1 || conflicts.Load() != 7 {
		t.Errorf("saved %d, conflicts %d", saved.Load(), conflicts.Load())
	}
}

// Any failure of the database answers 500 without details.
func TestDatabaseFailure(t *testing.T) {
	e := apptest.New(t, nil)
	if _, err := postgres.Exec(t.Context(), e.DB, "ALTER TABLE users ADD COLUMN extra text NOT NULL"); err != nil {
		t.Fatal(err)
	}
	r := e.Do(t, "POST", "/users", `{"name":"Ada","email":"ada@example.com","age":30}`)
	wantError(t, r, 500, "INTERNAL_ERROR")
	if text := e.Log.Text(""); strings.Contains(text, "ada@") || !strings.Contains(text, "error web") {
		t.Errorf("got log %s", text)
	}
}
