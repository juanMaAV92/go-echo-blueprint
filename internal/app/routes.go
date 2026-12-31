package app

import (
	"errors"
	"net/http"

	"github.com/juanMaAV92/go-blueprint/internal/user"
	apperrors "github.com/juanMaAV92/go-utils/errors"
	"github.com/juanMaAV92/go-utils/logger"
	"github.com/juanMaAV92/go-utils/postgres"
	"github.com/juanMaAV92/go-utils/web"
)

var healthPaths = []string{"/health", "/health/live", "/health/ready"}

func (a *App) routes(users *user.Service, log logger.Logger, checks ...web.Check) {
	a.mux.Use(
		web.RequestID(),
		except(web.Trace(), healthPaths...),
		web.AccessLog(log, web.SkipPaths(healthPaths...)),
		web.Recover(log),
		web.SecurityHeaders(web.SecurityConfig{}),
	)
	ready := a.Ready(checks...)
	a.mux.HandleHTTP("GET /health", ready)
	a.mux.HandleHTTP("GET /health/ready", ready)
	a.mux.HandleHTTP("GET /health/live", a.Live())

	user.Routes(func(pattern string, h web.Handler) { a.mux.Handle(pattern, Errors(h)) }, users)
}

// Errors gives their code to the failures that any route can have.
func Errors(h web.Handler) web.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		err := h(w, r)
		if errors.Is(err, postgres.ErrBusy) {
			return apperrors.New(http.StatusServiceUnavailable, "DATABASE_BUSY",
				[]string{"The database is busy, try again shortly"}).WithCause(err)
		}
		return err
	}
}

// except applies mw to all the requests but those to paths.
func except(mw web.Middleware, paths ...string) web.Middleware {
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, p := range paths {
				if r.URL.Path == p {
					next.ServeHTTP(w, r)
					return
				}
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}
