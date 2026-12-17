package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"time"

	"google.golang.org/api/googleapi"
)

const (
	defaultRetries        = 5
	defaultRetryDelay     = time.Second // 1+2+4+8+16 = ~31s in total
	defaultAttemptTimeout = 30 * time.Second
)

// rateLimitReasons are the 403 reasons Google uses for quota errors.
var rateLimitReasons = map[string]bool{
	"rateLimitExceeded":     true,
	"userRateLimitExceeded": true,
}

// isRetryable reports whether a failed Google API call is worth repeating:
// rate limiting, server errors and transient connection failures.
func isRetryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) {
		switch apiErr.Code {
		case 429, 500, 502, 503, 504:
			return true
		case 403:
			for _, item := range apiErr.Errors {
				if rateLimitReasons[item.Reason] {
					return true
				}
			}
		}
		return false
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) || errors.Is(err, io.ErrUnexpectedEOF)
}

// retryer repeats an operation with exponential backoff. The Google client for
// Go does not retry ordinary calls on its own, and it has no timeout, so every
// attempt also gets its own deadline: a stalled response is cut off and retried
// instead of hanging the run.
type retryer struct {
	retries int
	delay   time.Duration
	timeout time.Duration // per attempt; 0 means none
	sleep   func(context.Context, time.Duration) error
}

func defaultRetryer() retryer {
	return retryer{
		retries: defaultRetries, delay: defaultRetryDelay,
		timeout: defaultAttemptTimeout, sleep: sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// do runs op, retrying retryable failures and attempts that timed out, and
// returns the last error. op must use the context it is given.
func (r retryer) do(ctx context.Context, op func(context.Context) error) error {
	delay := r.delay
	for attempt := 0; ; attempt++ {
		attemptCtx, cancel := ctx, context.CancelFunc(func() {})
		if r.timeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, r.timeout)
		}
		err := op(attemptCtx)
		// our own attempt deadline fired, not the caller's: worth another try
		timedOut := err != nil && ctx.Err() == nil && attemptCtx.Err() == context.DeadlineExceeded
		cancel()

		if err == nil || attempt >= r.retries || (!timedOut && !isRetryable(err)) {
			return err
		}
		log.Printf("Retrying in %s after: %v", delay, err)
		if sleepErr := r.sleep(ctx, delay); sleepErr != nil {
			return err
		}
		delay *= 2
	}
}
