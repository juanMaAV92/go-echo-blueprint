// Package apptest runs the whole service in a test, over a Postgres database of its own.
package apptest

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/juanMaAV92/go-blueprint/internal/app"
	"github.com/juanMaAV92/go-blueprint/internal/config"
	"github.com/juanMaAV92/go-utils/postgres"
	"github.com/juanMaAV92/go-utils/postgres/pgtest"
)

// Env is the service under test.
type Env struct {
	*app.App
	Config config.Config
	DB     *postgres.DB // to look at the database directly
	Log    *Log
}

// Config returns a configuration over a new empty database. Its background work is off.
func Config(t testing.TB) config.Config {
	t.Helper()
	c := pgtest.New(t)
	return config.Config{
		Environment: "test",
		DB: postgres.Config{
			Host: c.Host, Port: c.Port, User: c.User, Password: c.Password, Name: c.Database,
			SSLMode: "disable", MaxPoolSize: 10, AcquireTimeout: 2 * time.Second,
		},
		StatementTimeout: 10 * time.Second,
		MigrateAtStart:   new(true),
		ShutdownTimeout:  5 * time.Second,
	}
}

// New starts the service, without listening. change may be nil.
func New(t testing.TB, change func(*config.Config)) *Env {
	t.Helper()
	cfg := Config(t)
	if change != nil {
		change(&cfg)
	}
	log := &Log{}
	a, err := app.New(t.Context(), cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	db, err := postgres.New(t.Context(), cfg.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := a.Close(ctx); err != nil {
			t.Error(err)
		}
		if err := db.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return &Env{App: a, Config: cfg, DB: db, Log: log}
}

// Response is an answer with its JSON body.
type Response struct {
	*httptest.ResponseRecorder
	JSON map[string]any
}

// Code returns the `code` of an error.
func (r Response) ErrorCode() string { s, _ := r.JSON["code"].(string); return s }

// Do makes a request. headers are pairs of name and value.
func (e *Env) Do(t testing.TB, method, path, body string, headers ...string) Response {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	e.Handler().ServeHTTP(w, r)
	out := Response{ResponseRecorder: w}
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &out.JSON); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, w.Body)
		}
	}
	return out
}
