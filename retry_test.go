package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/api/googleapi"
)

func gerr(code int, reasons ...string) error {
	e := &googleapi.Error{Code: code}
	for _, r := range reasons {
		e.Errors = append(e.Errors, googleapi.ErrorItem{Reason: r})
	}
	return fmt.Errorf("wrapped: %w", e)
}

func TestIsRetryable(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"403 rateLimitExceeded", gerr(403, "rateLimitExceeded"), true},
		{"403 userRateLimitExceeded", gerr(403, "userRateLimitExceeded"), true},
		{"403 forbidden", gerr(403, "forbidden"), false},
		{"403 no reason", gerr(403), false},
		{"429", gerr(429), true},
		{"500", gerr(500), true},
		{"502", gerr(502), true},
		{"503", gerr(503), true},
		{"504", gerr(504), true},
		{"404", gerr(404, "notFound"), false},
		{"410 gone", gerr(410), false},
		{"conn refused", &net.OpError{Op: "dial", Err: errors.New("refused")}, true},
		{"unexpected EOF", io.ErrUnexpectedEOF, true},
		{"cancelled", context.Canceled, false},
		{"plain error", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, c := range cases {
		if got := isRetryable(c.err); got != c.want {
			t.Errorf("%s: isRetryable = %v, want %v", c.name, got, c.want)
		}
	}
}

// fakeRetryer records the delays instead of sleeping.
func fakeRetryer(retries int) (retryer, *[]time.Duration) {
	var delays []time.Duration
	return retryer{
		retries: retries,
		delay:   time.Second,
		sleep: func(_ context.Context, d time.Duration) error {
			delays = append(delays, d)
			return nil
		},
	}, &delays
}

func TestRetryerBacksOffExponentially(t *testing.T) {
	r, delays := fakeRetryer(5)
	calls := 0
	err := r.do(context.Background(), func(context.Context) error {
		calls++
		return gerr(403, "rateLimitExceeded")
	})
	if err == nil {
		t.Fatal("want the last error after exhausting retries")
	}
	if calls != 6 { // first try + 5 retries
		t.Errorf("want 6 calls, got %d", calls)
	}
	want := []time.Duration{1, 2, 4, 8, 16}
	if len(*delays) != len(want) {
		t.Fatalf("delays = %v", *delays)
	}
	for i, w := range want {
		if (*delays)[i] != w*time.Second {
			t.Errorf("delay %d = %v, want %v", i, (*delays)[i], w*time.Second)
		}
	}
}

func TestRetryerSucceedsAfterTransientFailure(t *testing.T) {
	r, delays := fakeRetryer(5)
	calls := 0
	err := r.do(context.Background(), func(context.Context) error {
		calls++
		if calls < 3 {
			return gerr(503)
		}
		return nil
	})
	if err != nil || calls != 3 || len(*delays) != 2 {
		t.Errorf("err=%v calls=%d delays=%v", err, calls, *delays)
	}
}

func TestRetryerDoesNotRetryPermanentErrors(t *testing.T) {
	r, delays := fakeRetryer(5)
	calls := 0
	err := r.do(context.Background(), func(context.Context) error {
		calls++
		return gerr(404, "notFound")
	})
	if err == nil || calls != 1 || len(*delays) != 0 {
		t.Errorf("err=%v calls=%d delays=%v", err, calls, *delays)
	}
}

func TestRetryerStopsWhenSleepIsInterrupted(t *testing.T) {
	r := retryer{retries: 5, delay: time.Second, sleep: func(context.Context, time.Duration) error {
		return context.Canceled
	}}
	calls := 0
	err := r.do(context.Background(), func(context.Context) error {
		calls++
		return gerr(503)
	})
	if calls != 1 || err == nil {
		t.Errorf("err=%v calls=%d", err, calls)
	}
}

func TestRetryerTimesOutEachAttemptAndRetries(t *testing.T) {
	r, _ := fakeRetryer(2)
	r.timeout = 10 * time.Millisecond
	calls := 0
	err := r.do(context.Background(), func(ctx context.Context) error {
		calls++
		<-ctx.Done() // a stalled call: only the attempt deadline ends it
		return ctx.Err()
	})
	if err == nil || calls != 3 {
		t.Errorf("a hung attempt should be cut off and retried: err=%v calls=%d", err, calls)
	}
}

func TestRetryerStopsWhenParentContextEnds(t *testing.T) {
	r, _ := fakeRetryer(5)
	r.timeout = time.Second
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := r.do(ctx, func(c context.Context) error {
		calls++
		cancel()
		<-c.Done()
		return c.Err()
	})
	if err == nil || calls != 1 {
		t.Errorf("a cancelled run must not retry: err=%v calls=%d", err, calls)
	}
}
