package server

import (
	"github.com/juanMaAV92/go-echo-blueprint/internal/health"
	"github.com/juanMaAV92/go-echo-blueprint/internal/user"
	"github.com/juanMaAV92/go-utils/v2/middleware/identity"
	"github.com/labstack/echo/v4/middleware"
	"go.opentelemetry.io/contrib/instrumentation/github.com/labstack/echo/otelecho"
)

// Handlers aggregates all HTTP handlers.
// Add new handlers here as the service grows.
type Handlers struct {
	Health health.Handler
	User   user.Handler
}

// RegisterRoutes attaches global middleware and all route groups to the Echo instance.
func (s *Server) RegisterRoutes(h Handlers) {
	s.registerMiddleware()

	api := s.Echo.Group("/" + s.cfg.ServiceName)

	// Public routes — no identity required.
	// The users example is public so it runs with plain curl out of the box.
	health.RegisterRoutes(api, h.Health)
	user.RegisterRoutes(api, h.User)

	// Protected routes — identity middleware applied at group level.
	// Extend HeaderConfig.Extra for project-specific headers, and move feature
	// routes here to require identity: user.RegisterRoutes(protected, h.User).
	protected := api.Group("", identity.Middleware(identity.HeaderConfig{}))
	_ = protected
}

func (s *Server) registerMiddleware() {
	s.Echo.Use(middleware.Recover())
	s.Echo.Use(middleware.RequestID())
	s.Echo.Use(otelecho.Middleware(s.cfg.ServiceName))
}
