package jobs

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/juanMaAV92/go-utils/logger"
)

func TestEvery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		var runs, running atomic.Int32
		done := make(chan struct{})
		go func() {
			defer close(done)
			Every(ctx, logger.New("t", "test", logger.WithLevel(logger.FatalLevel)), "job", time.Second, func(context.Context) {
				if running.Add(1) != 1 {
					t.Error("it overlaps with itself")
				}
				defer running.Add(-1)
				if runs.Add(1) == 1 {
					panic("boom") // it does not stop the next ones
				}
				time.Sleep(1500 * time.Millisecond)
			})
		}()
		time.Sleep(900 * time.Millisecond)
		if n := runs.Load(); n != 0 {
			t.Errorf("the first run waits: got %d", n)
		}
		time.Sleep(9 * time.Second)
		if n := runs.Load(); n < 4 {
			t.Errorf("got %d runs", n)
		}
		stop()
		<-done // it waits for the run in progress
		if running.Load() != 0 {
			t.Error("it ended with a run in progress")
		}
	})
}
