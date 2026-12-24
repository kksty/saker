package testutil

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/kksty/saker/internal/connectretry"
)

var FixtureWindow = 20 * time.Second

const FixtureAttempt = 3 * time.Second

func FixtureContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), FixtureWindow)
}

func RetryConnect[T any](t *testing.T, what string, fn func() (T, error)) (T, error) {
	t.Helper()
	return RetryConnectWhen(t, what, fn, isDialFailure)
}

func RetryConnectWhen[T any](t *testing.T, what string, fn func() (T, error), dialFailed func(error) bool) (T, error) {
	t.Helper()
	deadline := time.Now().Add(FixtureWindow)
	var zero T
	var last error
	for attempt := 1; ; attempt++ {
		value, err := fn()
		if err == nil {
			return value, nil
		}
		last = err
		if !dialFailed(err) {
			return zero, err
		}
		wait := connectretry.WaitForNext(attempt, deadline)
		if wait <= 0 {
			t.Logf("connect retry for %s gave up after %d attempts inside %s: %v (reported as-is)",
				what, attempt, FixtureWindow, last)
			return zero, last
		}
		noteRetry(what, err)
		t.Logf("connect retry %d for %s in %s: %v", attempt, what, wait.Round(time.Millisecond), err)
		time.Sleep(wait)
	}
}

func IsConnectTimeout(err error) bool { return connectretry.IsTimeout(err) }

func isDialFailure(err error) bool {
	var opErr *net.OpError
	if !errors.As(err, &opErr) {
		return false
	}
	return opErr.Op == "dial"
}
