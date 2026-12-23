package service

import (
	"context"
	"fmt"
	"time"
)

const (
	repeatWait = 10 * time.Second
	repeatPoll = 50 * time.Millisecond
)

// awaitOtherExecution answers a request to execute something that another request
// is executing right now: it waits for the result of that one. status returns the
// current status.
func awaitOtherExecution(ctx context.Context, status func() (string, error)) error {
	ctx, cancel := context.WithTimeout(ctx, repeatWait)
	defer cancel()
	for {
		current, err := status()
		if err != nil {
			return err
		}
		if current == "completed" {
			return nil
		}
		if current != "processing" {
			return fmt.Errorf("status is %q: %w", current, ErrNotPending)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("still being executed: %w", ErrNotPending)
		case <-time.After(repeatPoll):
		}
	}
}
