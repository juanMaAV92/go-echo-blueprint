package user_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/apptest"
	"github.com/juanMaAV92/go-blueprint/internal/client"
	"github.com/juanMaAV92/go-blueprint/internal/config"
	"github.com/juanMaAV92/go-blueprint/internal/user"
	"github.com/juanMaAV92/go-utils/postgres"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// remote is the account and the notification service. The accounts are kept by their key.
type remote struct {
	mu       sync.Mutex
	accounts map[string]string
	calls    []string
	mail     []string // the keys of the emails
	traces   []string

	// before runs at the start of each call, without the lock. If it returns true it has answered.
	before func(w http.ResponseWriter, r *http.Request) bool
	// after runs once an account is created, before the answer. If it returns true it has answered.
	after func(w http.ResponseWriter, r *http.Request) bool
}

func (s *remote) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&body) // also lets the server notice that the caller left
	key := r.Header.Get("Idempotency-Key")
	call, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	s.mu.Lock()
	s.calls = append(s.calls, r.Method+" "+call)
	s.traces = append(s.traces, r.Header.Get("Traceparent"))
	s.mu.Unlock()
	if s.before != nil && s.before(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPost && call == "accounts":
		s.mu.Lock()
		s.accounts[key] = "acc-" + key
		s.mu.Unlock()
		if s.after == nil || !s.after(w, r) {
			_, _ = io.WriteString(w, `{"id":"acc-`+key+`"}`)
		}
	case r.Method == http.MethodDelete:
		s.mu.Lock()
		delete(s.accounts, strings.TrimPrefix(r.URL.Path, "/accounts/"))
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case call == "accounts":
		_, _ = io.WriteString(w, `{"status":"active"}`)
	case r.Method == http.MethodPost:
		s.mu.Lock()
		s.mail = append(s.mail, key)
		s.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	default:
		_, _ = io.WriteString(w, `{"email":true,"push":false}`)
	}
}

func (s *remote) made() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.calls, ", ")
}

func (s *remote) kept() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for _, id := range s.accounts {
		ids = append(ids, id)
	}
	return ids
}

// withRemote starts the service against r, and creates a user.
func withRemote(t *testing.T, r *remote) (e *apptest.Env, id string) {
	t.Helper()
	r.accounts = map[string]string{}
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	e = apptest.New(t, func(c *config.Config) {
		c.Account = client.Config{URL: srv.URL, Timeout: 500 * time.Millisecond}
		c.Notification = c.Account
	})
	return e, create(t, e, "ada@x.com")
}

func answers(status int) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(status); return true }
}

func TestLinkAccount(t *testing.T) {
	r := &remote{}
	e, id := withRemote(t, r)
	first := e.Do(t, "POST", "/users/"+id+"/account", "")
	if first.Code != 200 || len(r.kept()) != 1 || first.JSON["account_id"] != r.kept()[0] || first.JSON["version"] != 1.0 {
		t.Fatalf("got %d %s", first.Code, first.Body)
	}
	again := e.Do(t, "POST", "/users/"+id+"/account", "")
	if again.Body.String() != first.Body.String() || r.made() != "POST accounts" {
		t.Errorf("a linked user needs no call: %s after %s", again.Body, r.made())
	}
	unknown := uuid.NewString()
	wantError(t, e.Do(t, "POST", "/users/"+unknown+"/account", ""), 404, "USER_NOT_FOUND")
	wantError(t, e.Do(t, "POST", "/users/x/account", ""), 404, "USER_NOT_FOUND")
}

func TestLinkAccount_Failures(t *testing.T) {
	lost := func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return true }
	for name, tc := range map[string]struct {
		before, after func(http.ResponseWriter, *http.Request) bool
		status        int
		code          string
	}{
		"rejected":          {before: func(w http.ResponseWriter, r *http.Request) bool { return r.Method == "POST" && answers(422)(w, r) }, status: 503, code: "ACCOUNT_SERVICE_UNAVAILABLE"},
		"created, no reply": {after: lost, status: 504, code: "ACCOUNT_SERVICE_TIMEOUT"},
		"created, then 500": {after: answers(500), status: 503, code: "ACCOUNT_SERVICE_UNAVAILABLE"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &remote{before: tc.before, after: tc.after}
			e, id := withRemote(t, r)
			wantError(t, e.Do(t, "POST", "/users/"+id+"/account", ""), tc.status, tc.code)
			if len(r.kept()) != 0 || !strings.HasSuffix(r.made(), "DELETE accounts") {
				t.Errorf("an account was left: %v after %s", r.kept(), r.made())
			}
			if got := e.Do(t, "GET", "/users/"+id, ""); got.JSON["account_id"] != nil {
				t.Errorf("got %s", got.Body)
			}
		})
	}
}

func TestLinkAccount_TwoAtOnce(t *testing.T) {
	var both sync.WaitGroup
	both.Add(2)
	r := &remote{after: func(http.ResponseWriter, *http.Request) bool { both.Done(); both.Wait(); return false }}
	e, id := withRemote(t, r)
	got := make([]apptest.Response, 2)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() { got[i] = e.Do(t, "POST", "/users/"+id+"/account", "") })
	}
	wg.Wait()
	kept := r.kept()
	if len(kept) != 1 {
		t.Fatalf("got the accounts %v", kept)
	}
	for _, g := range got {
		if g.Code != 200 || g.JSON["account_id"] != kept[0] {
			t.Errorf("got %d %s, and the account is %s", g.Code, g.Body, kept[0])
		}
	}
}

func TestLinkAccount_CallerLeaves(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	r := &remote{after: func(_ http.ResponseWriter, r *http.Request) bool { leave(); <-r.Context().Done(); return true }}
	e, id := withRemote(t, r)
	req := httptest.NewRequestWithContext(ctx, "POST", "/users/"+id+"/account", nil)
	e.Handler().ServeHTTP(httptest.NewRecorder(), req)
	if len(r.kept()) != 0 || r.made() != "POST accounts, DELETE accounts" {
		t.Errorf("an account was left: %v after %s", r.kept(), r.made())
	}
}

// failing is the real repository, with failures around it.
type failing struct {
	*user.Postgres
	link, unlink error
}

func (f failing) LinkAccount(ctx context.Context, id uuid.UUID, account string) (bool, error) {
	ok, err := f.Postgres.LinkAccount(ctx, id, account)
	return ok, errors.Join(err, f.link)
}

func (f failing) UnlinkAccount(ctx context.Context, id uuid.UUID, account string) error {
	return errors.Join(f.unlink, f.Postgres.UnlinkAccount(ctx, id, account))
}

func TestLinkAccount_NotSaved(t *testing.T) {
	broken := errors.New("broken")
	for name, tc := range map[string]struct {
		afterCommit  bool // the transaction is committed, but its answer is lost
		unlink       error
		kept, linked bool
	}{
		"before the commit":           {},
		"after the commit":            {afterCommit: true},
		"and it cannot be unlinked":   {afterCommit: true, unlink: broken, kept: true, linked: true},
		"nothing saved, nor unlinked": {unlink: broken},
	} {
		t.Run(name, func(t *testing.T) {
			r := &remote{}
			e, id := withRemote(t, r)
			repo := failing{Postgres: user.NewPostgres(e.DB), unlink: tc.unlink}
			if !tc.afterCommit {
				repo.link = broken
			}
			transactions := 0
			s := user.NewService(user.Deps{
				Users: repo, Log: e.Log, Accounts: client.NewAccounts(e.Config.Account, nil),
				Tx: func(ctx context.Context, fn func(context.Context) error) error {
					transactions++
					err := e.DB.Tx(ctx, fn)
					if tc.afterCommit && transactions == 1 {
						err = errors.Join(err, broken)
					}
					return err
				},
			})
			if _, err := s.LinkAccount(t.Context(), uuid.MustParse(id)); !errors.Is(err, broken) {
				t.Errorf("got %v", err)
			}
			got := e.Do(t, "GET", "/users/"+id, "")
			if (len(r.kept()) == 1) != tc.kept || (got.JSON["account_id"] != nil) != tc.linked {
				t.Errorf("accounts %v, user %s", r.kept(), got.Body)
			}
			left := e.Log.Text("the account may be left without its user")
			if (left != "") != tc.kept || tc.kept && (!strings.Contains(left, id) || !strings.Contains(left, strings.TrimPrefix(r.kept()[0], "acc-"))) {
				t.Errorf("got the log %q", left)
			}
		})
	}
}

// Without a free connection nothing is saved, so there is no link to clear before deleting.
func TestLinkAccount_DatabaseBusy(t *testing.T) {
	r := &remote{}
	e, id := withRemote(t, r)
	s := user.NewService(user.Deps{
		Users: user.NewPostgres(e.DB), Log: e.Log, Accounts: client.NewAccounts(e.Config.Account, nil),
		Tx: func(context.Context, func(context.Context) error) error { return postgres.ErrBusy },
	})
	if _, err := s.LinkAccount(t.Context(), uuid.MustParse(id)); !errors.Is(err, postgres.ErrBusy) {
		t.Errorf("got %v", err)
	}
	if len(r.kept()) != 0 {
		t.Errorf("an account was left: %v after %s", r.kept(), r.made())
	}
}

func TestProfile(t *testing.T) {
	r := &remote{}
	e, id := withRemote(t, r)
	got := e.Do(t, "GET", "/users/"+id+"/profile", "")
	account, present := got.JSON["account"]
	preferences, _ := got.JSON["preferences"].(map[string]any)
	if got.Code != 200 || !present || account != nil || preferences["email"] != true || preferences["push"] != false || r.made() != "GET notifications" {
		t.Fatalf("got %d %s after %s", got.Code, got.Body, r.made())
	}
	if u, _ := got.JSON["user"].(map[string]any); u["id"] != id {
		t.Errorf("got %s", got.Body)
	}

	linked := e.Do(t, "POST", "/users/"+id+"/account", "").JSON["account_id"]
	// Each call waits for the other: one after the other they would never end.
	var both sync.WaitGroup
	both.Add(2)
	r.before = func(http.ResponseWriter, *http.Request) bool { both.Done(); both.Wait(); return false }
	got = e.Do(t, "GET", "/users/"+id+"/profile", "")
	if a, _ := got.JSON["account"].(map[string]any); got.Code != 200 || a["id"] != linked || a["status"] != "active" {
		t.Errorf("got %d %s", got.Code, got.Body)
	}
	wantError(t, e.Do(t, "GET", "/users/x/profile", ""), 404, "USER_NOT_FOUND")
}

func TestProfile_OneFails(t *testing.T) {
	r := &remote{}
	e, id := withRemote(t, r)
	e.Do(t, "POST", "/users/"+id+"/account", "")
	cancelled := make(chan struct{})
	r.before = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasPrefix(r.URL.Path, "/notifications") {
			return answers(422)(w, r)
		}
		<-r.Context().Done()
		close(cancelled)
		return true
	}
	began := time.Now()
	wantError(t, e.Do(t, "GET", "/users/"+id+"/profile", ""), 503, "NOTIFICATION_SERVICE_UNAVAILABLE")
	if took := time.Since(began); took > 400*time.Millisecond {
		t.Errorf("it waited %s for the other call", took)
	}
	<-cancelled
}

func TestProfile_Trace(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	before, propagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(before); otel.SetTextMapPropagator(propagator) })
	r := &remote{}
	e, id := withRemote(t, r)
	e.Do(t, "POST", "/users/"+id+"/account", "")
	r.traces = nil
	got := e.Do(t, "GET", "/users/"+id+"/profile", "")
	want := got.Header().Get("X-Trace-Id")
	if _, err := trace.TraceIDFromHex(want); err != nil || len(r.traces) != 2 {
		t.Fatalf("got %q and %v", want, r.traces)
	}
	for _, sent := range r.traces {
		if !strings.Contains(sent, want) {
			t.Errorf("got %q, want the trace %s", sent, want)
		}
	}
}

func TestEvents(t *testing.T) {
	r := &remote{}
	fails := true
	r.before = func(w http.ResponseWriter, _ *http.Request) bool {
		if fails {
			w.WriteHeader(500)
		}
		return fails
	}
	e, id := withRemote(t, r)
	e.Do(t, "PUT", "/users/"+id, `{"name":"Ada","email":"ada@x.com","age":36}`)
	e.Do(t, "PUT", "/users/"+id, `{"name":"Ada","email":"ada@x.com","age":36,"version":0}`) // rejected
	if n := e.Events().RunOnce(t.Context()); n != 3 {
		t.Errorf("got %d deliveries", n)
	}
	if made := r.made(); made != "POST notifications" {
		t.Errorf("one attempt each time: %s", made)
	}
	fails = false
	if _, err := e.DB.Pool().Exec(t.Context(), "UPDATE outbox SET next_attempt_at = now() WHERE status = 'PENDING'"); err != nil {
		t.Fatal(err)
	}
	var delivery string
	if err := e.DB.Pool().QueryRow(t.Context(), "SELECT id::text FROM outbox WHERE handler = 'welcome-email'").Scan(&delivery); err != nil {
		t.Fatal(err)
	}
	e.Events().RunOnce(t.Context())
	if len(r.mail) != 1 || r.mail[0] != delivery {
		t.Errorf("got %v, want the id of the delivery, %s", r.mail, delivery)
	}
	audit := e.Log.Text("info audit")
	if strings.Count(audit, "\n") != 1 || strings.Count(audit, id) != 2 || !strings.Contains(audit, "user_version 1") {
		t.Errorf("got %s", audit)
	}
	if text := e.Log.Text("ada@x.com") + e.Log.Text("Ada"); text != "" {
		t.Errorf("personal data in %s", text)
	}
}

func TestReportTotal(t *testing.T) {
	e := apptest.New(t, nil)
	create(t, e, "ada@x.com")
	s := user.NewService(user.Deps{Users: user.NewPostgres(e.DB), Log: e.Log})
	s.ReportTotal(t.Context())
	if got := e.Log.Text("Users total"); got != "info user_stats_job Users total total 1" {
		t.Errorf("got %q", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.ReportTotal(ctx)
	if e.Log.Text("Users total not read") == "" {
		t.Error("a failure must be logged")
	}
}
