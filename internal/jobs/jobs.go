// Package jobs runs work that repeats.
package jobs

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/juanMaAV92/go-utils/logger"
)

// Every calls fn each interval until ctx ends, and waits for the run in progress. A run never
// overlaps with the previous one: those it did not leave time for are skipped. A panic is
// logged and the next run takes place.
//
// Each instance of the service runs it. If only one must, take a lock in fn: postgres.LockTx.
func Every(ctx context.Context, log logger.Logger, name string, interval time.Duration, fn func(ctx context.Context)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if ctx.Err() != nil {
			return
		}
		run(ctx, log, name, fn)
	}
}

func run(ctx context.Context, log logger.Logger, name string, fn func(ctx context.Context)) {
	defer func() {
		if v := recover(); v != nil {
			// Not the value: it could quote personal data.
			log.Error(ctx, "job."+name, "the job panicked", "stack", string(debug.Stack()))
		}
	}()
	fn(ctx)
}
