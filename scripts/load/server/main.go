// Command server is the service with one more route, GET /load/slow: a query that takes 50 ms,
// so that the limit is the database and not the CPU. It is only for peak.sh.
package main

import (
	"context"
	"net/http"

	"github.com/juanMaAV92/go-blueprint/internal/app"
	"github.com/juanMaAV92/go-blueprint/internal/config"
	"github.com/juanMaAV92/go-utils/logger"
	"github.com/juanMaAV92/go-utils/postgres"
	"github.com/juanMaAV92/go-utils/web"
)

func main() {
	ctx := context.Background()
	cfg, err := config.Load()
	log := logger.New(config.ServiceName, cfg.Environment)
	if err == nil {
		err = run(ctx, cfg, log)
	}
	if err != nil {
		log.Fatal(ctx, "main", "the service ended with an error", "error", err)
	}
}

func run(ctx context.Context, cfg config.Config, log logger.Logger) error {
	a, err := app.New(ctx, cfg, log)
	if err != nil {
		return err
	}
	a.Mux().Handle("GET /load/slow", app.Errors(func(w http.ResponseWriter, r *http.Request) error {
		if _, err := postgres.Exec(r.Context(), a.Database(), "SELECT pg_sleep(0.05)"); err != nil {
			return err
		}
		return web.JSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
	return a.Run(ctx)
}
