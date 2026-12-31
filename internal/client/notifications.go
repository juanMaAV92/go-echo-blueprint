package client

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/user"
	"github.com/juanMaAV92/go-utils/logger"
)

// Notifications is the notification service.
type Notifications struct{ service }

// NewNotifications returns a client. Share it: it has its own connections.
func NewNotifications(cfg Config, log logger.Logger) *Notifications {
	return &Notifications{newService("notification", cfg, log)}
}

var _ user.Notifications = (*Notifications)(nil)

// Preferences returns how a user wants to be told things.
func (n *Notifications) Preferences(ctx context.Context, userID uuid.UUID) (user.Preferences, error) {
	var out struct{ Email, Push *bool } // a value that is missing is not a no
	if err := n.call(ctx, http.MethodGet, "/notifications/preferences/"+userID.String(), nil, &out); err != nil {
		return user.Preferences{}, err
	}
	if out.Email == nil || out.Push == nil {
		return user.Preferences{}, n.failed(errUnreadable)
	}
	return user.Preferences{Email: *out.Email, Push: *out.Push}, nil
}

type notification struct {
	Template  string            `json:"template"`
	Recipient string            `json:"recipient"`
	Data      map[string]string `json:"data"`
}

// SendWelcome tries only once: the outbox calls it again later, with the same key.
func (n *Notifications) SendWelcome(ctx context.Context, key uuid.UUID, name, email string) error {
	return n.try(ctx, 1, http.MethodPost, "/notifications",
		notification{"welcome", email, map[string]string{"name": name}}, nil, idempotencyKey(key))
}
