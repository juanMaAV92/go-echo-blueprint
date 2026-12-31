// Package client calls the other services over HTTP.
package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	apperrors "github.com/juanMaAV92/go-utils/errors"
	"github.com/juanMaAV92/go-utils/httpclient"
	"github.com/juanMaAV92/go-utils/logger"
	"github.com/juanMaAV92/go-utils/postgres"
	"github.com/juanMaAV92/go-utils/retry"
)

// Config says how to call a service.
type Config struct {
	URL     string        `env:"URL"`
	Timeout time.Duration `env:"TIMEOUT" default:"5s"` // of each attempt
	Log     bool          `env:"LOG" default:"false"`  // one line per call, without its body
}

// service is another service. Every call goes through call.
type service struct {
	name string // in its errors: "account"
	http httpclient.Client
}

func newService(name string, cfg Config, log logger.Logger) service {
	return service{name, httpclient.New(log,
		httpclient.WithServiceName(name),
		httpclient.WithBaseURL(strings.TrimSuffix(cfg.URL, "/")),
		httpclient.WithTimeout(cfg.Timeout),
		httpclient.WithLogging(cfg.Log),
	)}
}

// errInTx is a mistake of the code: a connection of the database would wait for the network.
var errInTx = errors.New("client: another service was called inside a transaction")

var errUnreadable = errors.New("the response is not what was expected")

// call makes a request that can be repeated: it tries twice what may go away by itself. out is
// nil if the body does not matter. The error is ready for the caller of this service, and says
// nothing of what the other one answered: that status is not about the request of our caller.
func (s service) call(ctx context.Context, method, path string, body, out any, opts ...httpclient.RequestOption) error {
	return s.try(ctx, 2, method, path, body, out, opts...)
}

func (s service) try(ctx context.Context, attempts int, method, path string, body, out any, opts ...httpclient.RequestOption) error {
	if postgres.InTx(ctx) {
		return errInTx
	}
	policy := retry.Policy{Attempts: attempts, MaxDelay: time.Second, Retryable: passing}
	_, err := retry.Do(ctx, policy, func(ctx context.Context) (struct{}, error) {
		resp, err := s.http.Do(ctx, method, path, body, opts...)
		if err == nil && out != nil && resp.JSON(out) != nil {
			err = errUnreadable // the cause could quote the body
		}
		return struct{}{}, err
	})
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("client: %s: %w", s.name, err) // the caller left, or has no more time
	}
	return s.failed(err)
}

// passing reports whether a failure may go away by itself: no answer, a 5xx, 408 or 429.
func passing(err error) bool {
	if status, ok := errors.AsType[*httpclient.StatusError](err); ok {
		return status.StatusCode >= 500 || status.Retryable()
	}
	return !errors.Is(err, errUnreadable) && !errors.Is(err, httpclient.ErrResponseTooLarge)
}

func (s service) failed(cause error) error {
	code := strings.ToUpper(s.name) + "_SERVICE_"
	if netErr, ok := errors.AsType[net.Error](cause); ok && netErr.Timeout() || errors.Is(cause, context.DeadlineExceeded) {
		return apperrors.New(http.StatusGatewayTimeout, code+"TIMEOUT",
			[]string{"The " + s.name + " service did not answer in time"}).WithCause(cause)
	}
	return apperrors.New(http.StatusServiceUnavailable, code+"UNAVAILABLE",
		[]string{"The " + s.name + " service is not available, try again later"}).WithCause(cause)
}

func idempotencyKey(key fmt.Stringer) httpclient.RequestOption {
	return httpclient.WithHeader("Idempotency-Key", key.String())
}
