// Package app builds the service: it creates what each part needs and joins them.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/juanMaAV92/go-blueprint/internal/client"
	"github.com/juanMaAV92/go-blueprint/internal/config"
	"github.com/juanMaAV92/go-blueprint/internal/events"
	"github.com/juanMaAV92/go-blueprint/internal/jobs"
	"github.com/juanMaAV92/go-blueprint/internal/tracing"
	"github.com/juanMaAV92/go-blueprint/internal/user"
	"github.com/juanMaAV92/go-blueprint/migrations"
	"github.com/juanMaAV92/go-utils/logger"
	"github.com/juanMaAV92/go-utils/postgres"
	"github.com/juanMaAV92/go-utils/web"
)

// closeTimeout is what the deliveries in progress have to end. With ShutdownTimeout and the
// flush of the traces it must stay under the 30 s that ECS and Kubernetes give.
const closeTimeout = 5 * time.Second

// App is the service, ready to run.
type App struct {
	*web.Server
	mux     *web.Mux
	db      *postgres.DB
	events  *events.Bus
	closers []func(ctx context.Context) error // in the order they must run
}

// New connects to the database and builds the service. It does not listen yet: see Run.
func New(ctx context.Context, cfg config.Config, log logger.Logger) (_ *App, err error) {
	if cfg.MigrateAtStart {
		if err := Migrate(ctx, cfg); err != nil {
			return nil, err
		}
	}
	a := &App{mux: web.NewMux(log)}
	defer func() {
		if err != nil {
			err = errors.Join(err, a.Close(context.WithoutCancel(ctx)))
		}
	}()

	statementTimeout := strconv.FormatInt(cfg.StatementTimeout.Milliseconds(), 10)
	a.db, err = postgres.New(ctx, cfg.DB, log, postgres.WithPoolConfig(func(c *pgxpool.Config) {
		// In the server, so that a query is cancelled even if this process is gone.
		c.ConnConfig.RuntimeParams["statement_timeout"] = statementTimeout
	}))
	if err != nil {
		return nil, err
	}
	a.closeFirst(a.db.Close)

	// Readiness has its own connection: in a spike all the others are busy, and that is no
	// reason to take the instance out of the balancer.
	alone := cfg.DB
	alone.MaxPoolSize, alone.MinConns, alone.AcquireTimeout = 1, 0, time.Second
	health, err := postgres.New(ctx, alone, nil)
	if err != nil {
		return nil, err
	}
	a.closeFirst(health.Close)

	a.Server = web.NewServer(fmt.Sprintf(":%d", cfg.Port), a.mux, log,
		web.WithDrainDelay(cfg.ShutdownDelay), web.WithShutdownTimeout(cfg.ShutdownTimeout), web.WithCloseTimeout(closeTimeout))
	a.OnClose("app", a.Close)

	a.events = events.NewBus(a.db, log)
	a.closeFirst(a.events.Stop)
	users := user.NewService(user.Deps{
		Users: user.NewPostgres(a.db),
		Tx:    func(ctx context.Context, fn func(ctx context.Context) error) error { return a.db.Tx(ctx, fn) },

		Publish:       a.events.Publish,
		Accounts:      client.NewAccounts(cfg.Account, log),
		Notifications: client.NewNotifications(cfg.Notification, log),
		Log:           log,
	})
	users.Handle(a.events)
	a.routes(users, log, web.Check{Name: "database", Fn: func(ctx context.Context) error {
		return health.Ping(tracing.Unsampled(ctx))
	}})

	// The last thing: nothing can fail after this.
	if cfg.RelayEnabled {
		a.events.Start()
	}
	if cfg.JobsEnabled {
		a.every(log, "user-stats", 5*time.Minute, users.ReportTotal)
	}
	return a, nil
}

// every runs fn each interval until the service closes. See jobs.Every.
func (a *App) every(log logger.Logger, name string, interval time.Duration, fn func(ctx context.Context)) {
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		jobs.Every(ctx, log, name, interval, fn)
	}()
	a.closeFirst(func(ctx context.Context) error {
		cancel()
		select {
		case <-ended:
			return nil
		case <-ctx.Done():
			return fmt.Errorf("the job %s did not end in time: %w", name, ctx.Err())
		}
	})
}

// closeFirst registers how to close a resource, before those already registered.
func (a *App) closeFirst(fn func(ctx context.Context) error) {
	a.closers = append([]func(context.Context) error{fn}, a.closers...)
}

// Close frees the resources, the last one created first. Run calls it when it ends.
func (a *App) Close(ctx context.Context) error {
	var errs []error
	for _, fn := range a.closers {
		errs = append(errs, fn(ctx))
	}
	a.closers = nil
	return errors.Join(errs...)
}

// Handler returns all the routes, with their middlewares.
func (a *App) Handler() http.Handler { return a.mux }

// Mux, Database and Events let the tests add routes and queries.
func (a *App) Mux() *web.Mux { return a.mux }

// Database returns the pool the requests use.
func (a *App) Database() *postgres.DB { return a.db }

// Events returns the bus: a test delivers what was published with RunOnce.
func (a *App) Events() *events.Bus { return a.events }

// Migrate applies the migrations that are missing.
func Migrate(ctx context.Context, cfg config.Config) error {
	return postgres.RunMigrationsFS(ctx, cfg.DB, migrations.Files, ".")
}
