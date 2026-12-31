package user

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	apperrors "github.com/juanMaAV92/go-utils/errors"
	"github.com/juanMaAV92/go-utils/saga"
)

// undoTimeout is enough to clear the link and to try to delete the account twice.
const undoTimeout = 15 * time.Second

// LinkAccount creates an account in the other service and saves its id. It does nothing if the
// user already has one.
//
// It is a saga: the call and the database cannot share a transaction, so a failure is undone.
// Each request creates its account with its own key, and only deletes that one. Of two requests
// at once the database decides which one wins; the other deletes its account and returns the
// user as the winner left it.
//
// A user never keeps the id of a deleted account: first the link is cleared, and if that fails
// the account stays. It also stays if the process dies midway, because the undo is in memory.
func (s *Service) LinkAccount(ctx context.Context, id uuid.UUID) (User, error) {
	u, err := s.Users.Find(ctx, id)
	if err != nil || u.AccountID != nil {
		return u, err
	}
	linked, err := s.link(ctx, u)
	if e, ok := errors.AsType[*apperrors.ErrorResponse](err); ok && e.Code == codeAlreadyLinked {
		if current, findErr := s.Users.Find(ctx, id); findErr == nil && current.AccountID != nil {
			return current, nil
		}
	}
	return linked, err
}

func (s *Service) link(ctx context.Context, u User) (linked User, err error) {
	key := uuid.New() // chosen here, to delete the account even if its creation never answered
	err = saga.Run(ctx, "link_account", s.Log, func(sg *saga.Saga) error {
		accountID, err := saga.Do(sg, "create_account",
			func(ctx context.Context) (string, error) { return s.Accounts.Create(ctx, key, u.Email) },
			func(ctx context.Context, accountID string, _ error) error {
				if accountID != "" { // save_account may fail after its commit
					if err := s.Tx(ctx, func(ctx context.Context) error { return s.Users.UnlinkAccount(ctx, u.ID, accountID) }); err != nil {
						return err
					}
				}
				return s.Accounts.DeleteByKey(ctx, key)
			})
		if err != nil {
			return err
		}
		linked, err = saga.Do(sg, "save_account",
			func(ctx context.Context) (User, error) { return s.saveAccount(ctx, u.ID, accountID) },
			nil) // undone by create_account
		return err
	}, saga.WithUndoTimeout(undoTimeout))
	if err != nil {
		return User{}, err
	}
	return linked, nil
}

func (s *Service) saveAccount(ctx context.Context, id uuid.UUID, accountID string) (u User, err error) {
	err = s.Tx(ctx, func(ctx context.Context) error {
		saved, err := s.Users.LinkAccount(ctx, id, accountID)
		if err != nil {
			return err
		}
		if u, err = s.Users.Find(ctx, id); err != nil {
			return err
		}
		if !saved {
			return errAlreadyLinked(id)
		}
		return nil
	})
	return u, err
}
