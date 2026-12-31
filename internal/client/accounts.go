package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-blueprint/internal/user"
	"github.com/juanMaAV92/go-utils/httpclient"
	"github.com/juanMaAV92/go-utils/logger"
)

// maxAccountID is the size of the column, in characters.
const maxAccountID = 64

// Accounts is the account service.
type Accounts struct{ service }

// NewAccounts returns a client. Share it: it has its own connections.
func NewAccounts(cfg Config, log logger.Logger) *Accounts {
	return &Accounts{newService("account", cfg, log)}
}

var _ user.Accounts = (*Accounts)(nil)

// Create makes an account.
func (a *Accounts) Create(ctx context.Context, key uuid.UUID, email string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := a.call(ctx, http.MethodPost, "/accounts", map[string]string{"email": email}, &out, idempotencyKey(key))
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out.ID) == "" || utf8.RuneCountInString(out.ID) > maxAccountID {
		return "", a.failed(errUnreadable)
	}
	return out.ID, nil
}

// DeleteByKey deletes the account made with key, if there is one.
func (a *Accounts) DeleteByKey(ctx context.Context, key uuid.UUID) error {
	err := a.call(ctx, http.MethodDelete, "/accounts/"+key.String(), nil, nil)
	if status, ok := errors.AsType[*httpclient.StatusError](err); ok && status.StatusCode == http.StatusNotFound {
		return nil
	}
	return err
}

// Find returns an account.
func (a *Accounts) Find(ctx context.Context, id string) (user.Account, error) {
	var out struct {
		Status string `json:"status"`
	}
	if err := a.call(ctx, http.MethodGet, "/accounts/"+url.PathEscape(id), nil, &out); err != nil {
		return user.Account{}, err
	}
	if strings.TrimSpace(out.Status) == "" {
		return user.Account{}, a.failed(errUnreadable)
	}
	return user.Account{ID: id, Status: out.Status}, nil
}
