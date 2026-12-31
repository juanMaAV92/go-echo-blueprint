package user

import (
	"context"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

// Account is what the account service has of a user.
type Account struct{ ID, Status string }

// Preferences says how a user wants to be told things.
type Preferences struct{ Email, Push bool }

// Profile is a user with what the other services have of them.
type Profile struct {
	User        User
	Account     *Account // nil while there is none
	Preferences Preferences
}

// Profile asks both services at once, without holding a connection. It is all or nothing: the
// first call to fail cancels the other.
func (s *Service) Profile(ctx context.Context, id uuid.UUID) (Profile, error) {
	u, err := s.Users.Find(ctx, id)
	if err != nil {
		return Profile{}, err
	}
	p := Profile{User: u}
	g, ctx := errgroup.WithContext(ctx)
	if u.AccountID != nil {
		g.Go(func() error {
			account, err := s.Accounts.Find(ctx, *u.AccountID)
			p.Account = &account
			return err
		})
	}
	g.Go(func() (err error) {
		p.Preferences, err = s.Notifications.Preferences(ctx, id)
		return err
	})
	if err := g.Wait(); err != nil {
		return Profile{}, err
	}
	return p, nil
}
