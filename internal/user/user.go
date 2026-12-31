// Package user is the example of the blueprint: handler → service → repository.
package user

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/juanMaAV92/go-utils/errors"
)

// User is a person that uses the product. Email is unique and always normalized.
type User struct {
	ID        uuid.UUID `db:"id"`
	Name      string    `db:"name"`
	Email     string    `db:"email"`
	Age       int32     `db:"age"`
	Version   int64     `db:"version"`    // grows with each change
	AccountID *string   `db:"account_id"` // in the account service; nil until it is linked
}

// Changes is what a person can change of a user.
type Changes struct {
	Name  string
	Email string
	Age   int32
}

// maxLength is the size of the columns, in characters.
const maxLength = 255

// clean returns the changes ready to be stored, or an error with all that is wrong.
func (c Changes) clean() (Changes, error) {
	// The one form an email is compared and stored in: two spellings are one email.
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	var problems []string
	check := func(ok bool, problem string) {
		if !ok {
			problems = append(problems, problem)
		}
	}
	check(strings.TrimSpace(c.Name) != "", "Name is required")
	check(utf8.RuneCountInString(c.Name) <= maxLength, "Name must have at most 255 characters")
	check(!strings.ContainsFunc(c.Name, unicode.IsControl), "Name has characters that are not allowed")
	check(strings.Contains(c.Email, "@"), "Invalid email format")
	check(utf8.RuneCountInString(c.Email) <= maxLength, "Email must have at most 255 characters")
	check(!strings.ContainsFunc(c.Email, unicode.IsControl), "Email has characters that are not allowed")
	check(c.Age >= 18, "User must be at least 18 years old")
	if len(problems) > 0 {
		return c, errors.New(http.StatusBadRequest, errors.ValidationErrorCode, problems)
	}
	return c, nil
}

func errNotFound(id string) error {
	return errors.New(http.StatusNotFound, "USER_NOT_FOUND", []string{fmt.Sprintf("User %s not found", id)}).
		WithDetails(map[string]any{"user_id": id})
}

// errEmailTaken does not say which email: it is personal data.
func errEmailTaken(cause error) error {
	return errors.New(http.StatusConflict, "USER_EMAIL_TAKEN", []string{"That email is already in use"}).WithCause(cause)
}

func errVersionConflict(id uuid.UUID, expected *int64, current int64) error {
	details := map[string]any{"user_id": id, "current_version": current}
	if expected != nil {
		details["expected_version"] = *expected
	}
	return errors.New(http.StatusConflict, "USER_VERSION_CONFLICT",
		[]string{fmt.Sprintf("User %s was modified by someone else; reload and try again", id)}).
		WithDetails(details)
}

const codeAlreadyLinked = "ACCOUNT_ALREADY_LINKED"

// errAlreadyLinked means that another request linked an account to the user in the meantime.
func errAlreadyLinked(id uuid.UUID) error {
	return errors.New(http.StatusConflict, codeAlreadyLinked, []string{fmt.Sprintf("User %s already has an account", id)}).
		WithDetails(map[string]any{"user_id": id})
}
