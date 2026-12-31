package user

import (
	"context"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/events"
	"github.com/juanMaAV92/go-utils/pagination"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Created is published with each new user.
type Created struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email"`
}

// EventName is the name it is stored with.
func (Created) EventName() string { return "user.created" }

// Updated is published each time a person edits a user.
type Updated struct {
	ID      uuid.UUID `json:"id"`
	Version int64     `json:"version"`
}

// EventName is the name it is stored with.
func (Updated) EventName() string { return "user.updated" }

// Handle registers what the service does with each event. The audit has who, never their name
// or email. Its lines can be repeated: delivery_id tells a repetition from another event.
func (s *Service) Handle(bus *events.Bus) {
	events.On(bus, "audit-user-created", func(ctx context.Context, e Created, d events.Delivery) error {
		s.Log.Info(ctx, "audit", "User created", "user_id", e.ID, "delivery_id", d.ID)
		return nil
	})
	events.On(bus, "audit-user-updated", func(ctx context.Context, e Updated, d events.Delivery) error {
		s.Log.Info(ctx, "audit", "User updated", "user_id", e.ID, "user_version", e.Version, "delivery_id", d.ID)
		return nil
	})
	events.On(bus, "welcome-email", func(ctx context.Context, e Created, d events.Delivery) error {
		return s.Notifications.SendWelcome(ctx, d.ID, e.Name, e.Email)
	})
}

// ReportTotal logs how many users there are. Each run has its own trace.
func (s *Service) ReportTotal(ctx context.Context) {
	ctx, span := otel.Tracer("github.com/juanMaAV92/go-blueprint/internal/user").
		Start(ctx, "job user-stats", trace.WithNewRoot())
	defer span.End()
	page, err := s.Users.List(ctx, pagination.Params{Page: 1, Limit: 1})
	if err != nil {
		span.SetStatus(codes.Error, "not read")
		s.Log.Error(ctx, "user_stats_job", "Users total not read", "error", err)
		return
	}
	s.Log.Info(ctx, "user_stats_job", "Users total", "total", page.Meta.Total)
}
