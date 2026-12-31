package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/apptest"
	"github.com/juanMaAV92/go-blueprint/internal/client"
	apperrors "github.com/juanMaAV92/go-utils/errors"
)

type request struct {
	line, key string
	body      map[string]any
}

// server answers with answers, one for each request; the last one is repeated.
func server(t *testing.T, answers ...http.HandlerFunc) (cfg client.Config, seen func() []request) {
	t.Helper()
	got := make(chan request, 100)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := request{line: r.Method + " " + r.URL.EscapedPath(), key: r.Header.Get("Idempotency-Key")}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &req.body)
		}
		got <- req
		answers[min(int(n.Add(1)), len(answers))-1](w, r)
	}))
	t.Cleanup(srv.Close)
	return client.Config{URL: srv.URL, Timeout: 300 * time.Millisecond, Log: true}, func() (all []request) {
		for {
			select {
			case r := <-got:
				all = append(all, r)
			default:
				return all
			}
		}
	}
}

func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func slow(_ http.ResponseWriter, r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(2 * time.Second):
	}
}

func codeOf(err error) string {
	if e, ok := errors.AsType[*apperrors.ErrorResponse](err); ok {
		return e.Code
	}
	return ""
}

func TestAccounts_Create(t *testing.T) {
	const secret = "ada@x.com"
	unavailable, timeout := "ACCOUNT_SERVICE_UNAVAILABLE", "ACCOUNT_SERVICE_TIMEOUT"
	for name, tc := range map[string]struct {
		answers []http.HandlerFunc
		calls   int
		code    string
	}{
		"ok":                {[]http.HandlerFunc{answer(201, `{"id":"acc-1","new_field":1}`)}, 1, ""},
		"500, then ok":      {[]http.HandlerFunc{answer(500, `{"m":"`+secret+`"}`), answer(200, `{"id":"acc-1"}`)}, 2, ""},
		"429, then ok":      {[]http.HandlerFunc{answer(429, ``), answer(200, `{"id":"acc-1"}`)}, 2, ""},
		"always 503":        {[]http.HandlerFunc{answer(503, secret)}, 2, unavailable},
		"rejected":          {[]http.HandlerFunc{answer(422, `{"m":"`+secret+`"}`)}, 1, unavailable},
		"slow":              {[]http.HandlerFunc{slow}, 2, timeout},
		"not JSON":          {[]http.HandlerFunc{answer(200, secret)}, 1, unavailable},
		"without id":        {[]http.HandlerFunc{answer(200, `{"id":null}`)}, 1, unavailable},
		"blank id":          {[]http.HandlerFunc{answer(200, `{"id":"  "}`)}, 1, unavailable},
		"id too long":       {[]http.HandlerFunc{answer(200, `{"id":"`+strings.Repeat("ñ", 65)+`"}`)}, 1, unavailable},
		"id that fits":      {[]http.HandlerFunc{answer(200, `{"id":"`+strings.Repeat("ñ", 64)+`"}`)}, 1, ""},
		"without a body":    {[]http.HandlerFunc{answer(200, ``)}, 1, unavailable},
		"broken connection": {[]http.HandlerFunc{func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, answer(200, `{"id":"a"}`)}, 2, ""},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, seen := server(t, tc.answers...)
			log := &apptest.Log{}
			key := uuid.New()
			id, err := client.NewAccounts(cfg, log).Create(t.Context(), key, secret)
			if codeOf(err) != tc.code || (err == nil) != (id != "") {
				t.Errorf("got %q, %v", id, err)
			}
			calls := seen()
			if len(calls) != tc.calls {
				t.Errorf("got %d calls", len(calls))
			}
			for _, c := range calls {
				if c.line != "POST /accounts" || c.key != key.String() || c.body["email"] != secret {
					t.Errorf("got %+v", c)
				}
			}
			if text := log.Text(secret); text != "" || err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("personal data in %q or %v", text, err)
			}
		})
	}
}

func TestAccounts_NobodyListens(t *testing.T) {
	_, err := client.NewAccounts(client.Config{URL: "http://127.0.0.1:1", Timeout: time.Second}, nil).Find(t.Context(), "a")
	if e, ok := errors.AsType[*apperrors.ErrorResponse](err); !ok || e.HttpCode != 503 || e.Code != "ACCOUNT_SERVICE_UNAVAILABLE" || e.Details != nil {
		t.Errorf("got %v", err)
	}
}

func TestAccounts_DeleteAndFind(t *testing.T) {
	key := uuid.New()
	cfg, seen := server(t, answer(500, ""), answer(404, ""))
	if err := client.NewAccounts(cfg, nil).DeleteByKey(t.Context(), key); err != nil {
		t.Errorf("what does not exist is already deleted: %v", err)
	}
	if calls := seen(); len(calls) != 2 || calls[0].line != "DELETE /accounts/"+key.String() {
		t.Errorf("got %+v", calls)
	}

	cfg, seen = server(t, answer(200, `{"status":"active"}`))
	account, err := client.NewAccounts(cfg, nil).Find(t.Context(), "a/b?c")
	if err != nil || account.ID != "a/b?c" || account.Status != "active" {
		t.Errorf("got %+v, %v", account, err)
	}
	if calls := seen(); calls[0].line != "GET /accounts/a%2Fb%3Fc" {
		t.Errorf("got %+v", calls)
	}
	for name, a := range map[string]http.HandlerFunc{"unknown": answer(404, ""), "without status": answer(200, `{}`)} {
		cfg, _ := server(t, a)
		if _, err := client.NewAccounts(cfg, nil).Find(t.Context(), "a"); codeOf(err) != "ACCOUNT_SERVICE_UNAVAILABLE" {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestNotifications(t *testing.T) {
	id := uuid.New()
	cfg, seen := server(t, answer(200, `{"email":true,"push":false}`), answer(202, ""))
	n := client.NewNotifications(cfg, nil)
	if p, err := n.Preferences(t.Context(), id); err != nil || !p.Email || p.Push {
		t.Errorf("got %+v, %v", p, err)
	}
	if err := n.SendWelcome(t.Context(), id, "Ada", "ada@x.com"); err != nil {
		t.Error(err)
	}
	calls := seen()
	if len(calls) != 2 || calls[0].line != "GET /notifications/preferences/"+id.String() || calls[1].line != "POST /notifications" || calls[1].key != id.String() {
		t.Fatalf("got %+v", calls)
	}
	body := calls[1].body
	if data, _ := body["data"].(map[string]any); body["template"] != "welcome" || body["recipient"] != "ada@x.com" || data["name"] != "Ada" {
		t.Errorf("got %v", body)
	}

	cfg, _ = server(t, answer(200, `{"email":true}`))
	if _, err := client.NewNotifications(cfg, nil).Preferences(t.Context(), id); codeOf(err) != "NOTIFICATION_SERVICE_UNAVAILABLE" {
		t.Errorf("a missing value is not a no: %v", err)
	}
	cfg, seen = server(t, answer(500, ""))
	if err := client.NewNotifications(cfg, nil).SendWelcome(t.Context(), id, "", ""); err == nil || len(seen()) != 1 {
		t.Errorf("the outbox retries, not the client: %v", err)
	}
}

func TestCancelled(t *testing.T) {
	cfg, seen := server(t, slow)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := client.NewAccounts(cfg, nil).Find(ctx, "a"); err == nil || codeOf(err) != "" || len(seen()) != 1 {
		t.Errorf("it must not go on, nor blame the other service: %v", err)
	}
}

// A connection of the database must not wait for another service.
func TestInsideTransaction(t *testing.T) {
	e := apptest.New(t, nil)
	cfg, seen := server(t, answer(200, `{"status":"active"}`))
	err := e.DB.Tx(t.Context(), func(ctx context.Context) error {
		_, err := client.NewAccounts(cfg, nil).Find(ctx, "a")
		return err
	})
	if err == nil || codeOf(err) != "" || len(seen()) != 0 {
		t.Errorf("got %v", err)
	}
}
