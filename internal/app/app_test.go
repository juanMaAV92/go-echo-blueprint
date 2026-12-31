package app_test

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/juanMaAV92/go-blueprint/internal/app"
	"github.com/juanMaAV92/go-blueprint/internal/apptest"
	"github.com/juanMaAV92/go-blueprint/internal/config"
	"github.com/juanMaAV92/go-blueprint/migrations"
	"github.com/juanMaAV92/go-utils/errors"
	"github.com/juanMaAV92/go-utils/postgres"
	"github.com/juanMaAV92/go-utils/web"
)

func TestHealth(t *testing.T) {
	e := apptest.New(t, nil)
	for _, path := range []string{"/health", "/health/live", "/health/ready"} {
		if r := e.Do(t, "GET", path, ""); r.Code != 200 {
			t.Errorf("%s: got %d %s", path, r.Code, r.Body)
		}
	}
	if text := e.Log.Text("http.server"); text != "" {
		t.Errorf("health checks leave no line: %s", text)
	}
	if err := e.Close(t.Context()); err != nil { // like a database that went away
		t.Fatal(err)
	}
	if live, ready := e.Do(t, "GET", "/health/live", "").Code, e.Do(t, "GET", "/health/ready", "").Code; live != 200 || ready != 503 {
		t.Errorf("without a database: live %d, ready %d", live, ready)
	}
}

// A spike must not take the instance out of the balancer.
func TestReady_PoolBusy(t *testing.T) {
	e := apptest.New(t, func(c *config.Config) { c.DB.MaxPoolSize, c.DB.AcquireTimeout = 1, 50*time.Millisecond })
	holding, release := make(chan struct{}), make(chan struct{})
	e.Mux().Handle("GET /hold", func(w http.ResponseWriter, r *http.Request) error {
		return e.Database().Tx(r.Context(), func(context.Context) error { close(holding); <-release; return nil })
	})
	e.Mux().Handle("GET /query", app.Errors(func(_ http.ResponseWriter, r *http.Request) error {
		_, err := postgres.One[int](r.Context(), e.Database(), "SELECT 1")
		return err
	}))
	var wg sync.WaitGroup
	wg.Go(func() { e.Do(t, "GET", "/hold", "") })
	<-holding
	if r := e.Do(t, "GET", "/query", ""); r.Code != 503 || r.ErrorCode() != "DATABASE_BUSY" {
		t.Errorf("got %d %s", r.Code, r.Body)
	}
	if r := e.Do(t, "GET", "/health/ready", ""); r.Code != 200 {
		t.Errorf("ready: got %d %s", r.Code, r.Body)
	}
	close(release)
	wg.Wait()
}

func TestErrors(t *testing.T) {
	e := apptest.New(t, nil)
	e.Mux().Handle("POST /body", func(w http.ResponseWriter, r *http.Request) error {
		_, err := web.Bind[struct {
			N int `json:"n"`
		}](r)
		return err
	})
	e.Mux().Handle("GET /boom", func(http.ResponseWriter, *http.Request) error { return io.ErrUnexpectedEOF })
	e.Mux().Handle("GET /panic", func(http.ResponseWriter, *http.Request) error { panic("boom") })
	for _, c := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"GET", "/nothing", "", 404, "NOT_FOUND"},
		{"GET", "/body", "", 405, "METHOD_NOT_ALLOWED"},
		{"POST", "/body", "{", 400, "INVALID_REQUEST_BODY"},
		{"POST", "/body", `{"n":"x"}`, 400, "INVALID_REQUEST_BODY"},
		{"GET", "/boom", "", 500, errors.StatusInternalServerErrorCode},
		{"GET", "/panic", "", 500, "INTERNAL_ERROR"},
	} {
		r := e.Do(t, c.method, c.path, c.body)
		if r.Code != c.status || r.ErrorCode() != c.code || strings.Contains(r.Body.String(), "EOF") {
			t.Errorf("%s %s: got %d %s", c.method, c.path, r.Code, r.Body)
		}
	}
	if r := e.Do(t, "POST", "/body", `{"n":1}`, "Content-Type", "text/plain"); r.Code != 415 || r.ErrorCode() != "UNSUPPORTED_MEDIA_TYPE" {
		t.Errorf("got %d %s", r.Code, r.Body)
	}
}

func TestStatementTimeout(t *testing.T) {
	e := apptest.New(t, func(c *config.Config) { c.StatementTimeout = 100 * time.Millisecond })
	start := time.Now()
	if _, err := postgres.Exec(t.Context(), e.Database(), "SELECT pg_sleep(5)"); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("got %v after %s", err, time.Since(start))
	}
}

func TestMigrate(t *testing.T) {
	cfg := apptest.Config(t)
	for range 2 { // the second one has nothing to do
		if err := app.Migrate(t.Context(), cfg); err != nil {
			t.Fatal(err)
		}
	}
	db, err := postgres.New(t.Context(), cfg.DB, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close(t.Context()) }()
	run := func(suffix string, reverse bool) {
		t.Helper()
		names, err := fs.Glob(migrations.Files, "*"+suffix)
		if err != nil || len(names) == 0 {
			t.Fatal(names, err)
		}
		for i := range names {
			name := names[i]
			if reverse {
				name = names[len(names)-1-i]
			}
			sql, _ := fs.ReadFile(migrations.Files, name)
			if _, err := db.Pool().Exec(t.Context(), string(sql)); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	run(".down.sql", true)
	run(".up.sql", false)
}

func TestRun_FinishesWhatIsInProgress(t *testing.T) {
	cfg := apptest.Config(t)
	cfg.JobsEnabled, cfg.RelayEnabled = true, true
	a, err := app.New(t.Context(), cfg, &apptest.Log{})
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	a.Mux().Handle("GET /slow", func(w http.ResponseWriter, r *http.Request) error {
		close(started)
		<-release
		n, err := postgres.One[int](r.Context(), a.Database(), "SELECT 7") // the database is still open
		if err != nil {
			return err
		}
		return web.JSON(w, 200, n)
	})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- a.Run(ctx) }()
	for a.Addr() == nil {
		select {
		case err := <-ended:
			t.Fatal(err)
		case <-time.After(5 * time.Millisecond):
		}
	}
	type answer struct {
		status int
		body   string
	}
	got := make(chan answer, 1)
	go func() {
		resp, err := http.Get("http://" + a.Addr().String() + "/slow")
		if err != nil {
			got <- answer{body: err.Error()}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		got <- answer{resp.StatusCode, strings.TrimSpace(string(body))}
	}()
	<-started
	stop()
	close(release)
	if r := <-got; r != (answer{200, "7"}) {
		t.Errorf("got %+v", r)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
