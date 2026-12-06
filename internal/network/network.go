// Copyright (c) 2021-2026 Rustam Gilyazov and Contributors.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/trace"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rusq/slack"
	"golang.org/x/time/rate"
)

// defNumAttempts is the default number of retry attempts.
const (
	defNumAttempts = 3
)

var (
	// maxAllowedWaitTime is the maximum time to wait for a transient error.
	// The wait time for a transient error depends on the current retry
	// attempt number and is calculated as: (attempt+2)^3 seconds, capped at
	// maxAllowedWaitTime.
	maxAllowedWaitTime = 5 * time.Minute

	// waitFn returns the amount of time to wait before retrying depending on
	// the current attempt.  This variable exists to reduce the test time.
	waitFn    = cubicWait
	netWaitFn = expWait

	mu sync.RWMutex
)

func setWaitFunc(fn func(int) time.Duration) {
	mu.Lock()
	defer mu.Unlock()
	waitFn = fn
}

func wait(n int) time.Duration {
	mu.RLock()
	defer mu.RUnlock()
	return waitFn(n)
}

func netWait(n int) time.Duration {
	mu.RLock()
	defer mu.RUnlock()
	return netWaitFn(n)
}

// ErrRetryPlease should be returned by the callback function to indicate that
// the call should be retried.
var ErrRetryPlease = errors.New("retry")

// ErrRetryFailed is returned if number of retry attempts exceeded the retry
// attempts limit and function wasn't able to complete without errors.
type ErrRetryFailed struct {
	Err error
}

func (e *ErrRetryFailed) Error() string {
	return fmt.Sprintf("callback was unable to complete without errors within the allowed number of retries: %s", e.Err)
}

func (e *ErrRetryFailed) Unwrap() error {
	return e.Err
}

func (e *ErrRetryFailed) Is(target error) bool {
	_, ok := target.(*ErrRetryFailed)
	return ok
}

// RetryPolicy selects optional retry behavior.
type RetryPolicy uint8

// RetryReadOnly enables bounded retries of selected Slack API errors. Use only
// for read-only operations, which are safe to repeat.
const RetryReadOnly RetryPolicy = 1

type operationKey struct{}

// WithOperation labels rate-limit observations for the operation in progress.
func WithOperation(ctx context.Context, operation string) context.Context {
	return context.WithValue(ctx, operationKey{}, operation)
}

// RateLimitObserver receives each rate-limit response and returns a callback
// invoked when that response's retry wait ends. willWait distinguishes retry
// waits from direct failures. It is scoped to a run context.
type RateLimitObserver func(source string, delay time.Duration, warning, willWait bool) func()
type rateLimitObserverKey struct{}

func WithRateLimitObserver(ctx context.Context, observer RateLimitObserver) context.Context {
	return context.WithValue(ctx, rateLimitObserverKey{}, observer)
}

// RateLimitLogLevel is the level for routine rate-limit messages: Debug when an
// observer (the progress panel) already reports them, Info otherwise.
func RateLimitLogLevel(ctx context.Context) slog.Level {
	if HasRateLimitObserver(ctx) {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

func HasRateLimitObserver(ctx context.Context) bool {
	observer, ok := ctx.Value(rateLimitObserverKey{}).(RateLimitObserver)
	return ok && observer != nil
}

func ObserveRateLimit(ctx context.Context, source string, delay time.Duration) func() {
	return observeRateLimit(ctx, source, delay, true, false)
}

// ObserveRateLimitBeforeWait reports a response whose caller will retry after waiting.
func ObserveRateLimitBeforeWait(ctx context.Context, source string, delay time.Duration) func() {
	return observeRateLimit(ctx, source, delay, true, true)
}

// ObserveRateLimitWait continues an already-reported response's retry wait.
func ObserveRateLimitWait(ctx context.Context, source string, delay time.Duration) func() {
	return observeRateLimit(ctx, source, delay, false, true)
}

func observeRateLimit(ctx context.Context, source string, delay time.Duration, warning, willWait bool) func() {
	if observer, ok := ctx.Value(rateLimitObserverKey{}).(RateLimitObserver); ok && observer != nil {
		if operation, ok := ctx.Value(operationKey{}).(string); ok && operation != "" {
			source += " (" + operation + ")"
		}
		if done := observer(source, delay, warning, willWait); done != nil {
			return done
		}
	}
	return func() {}
}

type retryManagedKey struct{}

// RetryManaged reports whether the current operation is inside WithRetry.
func RetryManaged(ctx context.Context) bool {
	managed, _ := ctx.Value(retryManagedKey{}).(bool)
	return managed
}

type responseTrackingKey struct{}
type responseTracking struct{ rateLimited atomic.Bool }

// TrackResponses scopes response accounting to one API operation or retry attempt.
func TrackResponses(ctx context.Context) context.Context {
	if !HasRateLimitObserver(ctx) {
		return ctx
	}
	return context.WithValue(ctx, responseTrackingKey{}, &responseTracking{})
}
func responseObserved(ctx context.Context) bool {
	tracker, _ := ctx.Value(responseTrackingKey{}).(*responseTracking)
	return tracker != nil && tracker.rateLimited.Load()
}

// ObserveHTTPClient wraps a client only for observed runs. It reports each 429
// before Slack's client converts the response into an error, without changing it.
func ObserveHTTPClient(ctx context.Context, cl *http.Client) *http.Client {
	if !HasRateLimitObserver(ctx) {
		return cl
	}
	copy := *cl
	base := cl.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	copy.Transport = &observingTransport{base: base}
	return &copy
}

type observingTransport struct{ base http.RoundTripper }

func (t *observingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if resp != nil && resp.StatusCode == http.StatusTooManyRequests && HasRateLimitObserver(req.Context()) {
		if tracker, ok := req.Context().Value(responseTrackingKey{}).(*responseTracking); ok {
			tracker.rateLimited.Store(true)
		}
		delay := time.Duration(-1)
		if seconds, parseErr := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 64); parseErr == nil && seconds >= 0 && seconds <= int64((1<<63-1)/int64(time.Second)) {
			delay = time.Duration(seconds) * time.Second
		}
		done := func() {}
		if delay >= 0 && RetryManaged(req.Context()) {
			done = ObserveRateLimitBeforeWait(req.Context(), "Slack API", delay)
		} else {
			done = ObserveRateLimit(req.Context(), "Slack API", delay)
		}
		done()
	}
	return resp, err
}
func (t *observingTransport) Close() error {
	if closer, ok := t.base.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}
func (t *observingTransport) CloseIdleConnections() {
	if closer, ok := t.base.(interface{ CloseIdleConnections() }); ok {
		closer.CloseIdleConnections()
	}
}

// ObservedRateLimit marks an edge response that has already been observed.
type ObservedRateLimit struct{ Err error }

func (e *ObservedRateLimit) Error() string { return e.Err.Error() }
func (e *ObservedRateLimit) Unwrap() error { return e.Err }

// WithRetry will run the callback function fn. If the function returns
// slack.RateLimitedError, it will delay, and then call it again up to
// maxAttempts times. It will return an error if it runs out of attempts.
//
// With the read-only policy enabled, invalid_auth, fatal_error, internal_error,
// and service_unavailable use the configured attempt limit and backoff.
func WithRetry(ctx context.Context, lim *rate.Limiter, maxAttempts int, fn func(ctx context.Context) error, policies ...RetryPolicy) error {
	if maxAttempts == 0 {
		maxAttempts = defNumAttempts
	}
	lg := slog.With("maxAttempts", maxAttempts)

	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		// calling wait to ensure that we don't exceed the rate limit
		var err error
		trace.WithRegion(ctx, "WithRetry.wait", func() {
			err = lim.Wait(ctx)
		})
		if err != nil {
			return err
		}

		attemptCtx := TrackResponses(ctx)
		if HasRateLimitObserver(ctx) {
			attemptCtx = context.WithValue(attemptCtx, retryManagedKey{}, true)
		}
		cbErr := fn(attemptCtx)
		if errors.Is(cbErr, ErrRetryPlease) {
			// callback requested a retry.  Keep an earlier real error, if
			// any, but never report a nil one if every attempt asked for it.
			if lastErr == nil {
				lastErr = cbErr
			}
			lg.DebugContext(ctx, "retry requested", "attempt", attempt+1)
			continue
		}
		if cbErr == nil {
			// success
			return nil
		}
		lastErr = cbErr

		if !strings.EqualFold(cbErr.Error(), "pagination complete") && !errors.Is(cbErr, context.Canceled) {
			// let the upstream report the error, if necessary.
			lg.DebugContext(ctx, "WithRetry", "error", cbErr, "attempt", attempt+1)
		}
		var (
			rle *slack.RateLimitedError
			sce slack.StatusCodeError
			ne  *net.OpError // read tcp error: see #234
		)
		var slackCode string
		if slices.Contains(policies, RetryReadOnly) {
			if value, ok := errors.AsType[slack.SlackErrorResponse](cbErr); ok {
				slackCode = value.Err
			}
		}
		switch {
		case slackCode == "invalid_auth" || slackCode == "fatal_error" || slackCode == "internal_error" || slackCode == "service_unavailable":
			delay := wait(attempt)
			slog.WarnContext(ctx, "got retryable Slack API error, sleeping", "error", cbErr, "delay", delay.String())
			if err := SleepCtx(ctx, delay); err != nil {
				return err
			}
			continue
		case errors.Is(cbErr, io.EOF) || errors.Is(cbErr, io.ErrUnexpectedEOF):
			// EOF is a transient error
			delay := wait(attempt)
			slog.WarnContext(ctx, "got EOF, sleeping", "error", cbErr, "delay", delay.String())
			tracelogf(ctx, "info", "got EOF, sleeping %s (%s)", delay, cbErr)
			if err := SleepCtx(ctx, delay); err != nil {
				return err
			}
			slog.Debug("resuming after EOF")
			continue
		case errors.As(cbErr, &rle):
			slog.Log(ctx, RateLimitLogLevel(ctx), "got rate limited, sleeping", "retry_after", rle.RetryAfter.String(), "error", cbErr)
			var observed *ObservedRateLimit
			done := func() {}
			if errors.As(cbErr, &observed) {
				done = ObserveRateLimitWait(ctx, "Slack edge API", rle.RetryAfter)
			} else if responseObserved(attemptCtx) {
				done = ObserveRateLimitWait(ctx, "Slack API", rle.RetryAfter)
			} else {
				done = ObserveRateLimitBeforeWait(ctx, "Slack API", rle.RetryAfter)
			}
			tracelogf(ctx, "info", "got rate limited, sleeping %s (%s)", rle.RetryAfter, cbErr)
			if err := SleepCtx(ctx, rle.RetryAfter); err != nil {
				done()
				return err
			}
			done()
			slog.Log(ctx, RateLimitLogLevel(ctx), "resuming after rate limit")
			continue
		case errors.As(cbErr, &sce):
			if isRecoverable(sce.Code) {
				// possibly transient error
				delay := wait(attempt)
				slog.WarnContext(ctx, "got server error, sleeping", "status_code", sce.Code, "error", cbErr, "delay", delay.String())
				tracelogf(ctx, "info", "got server error %d, sleeping %s (%s)", sce.Code, delay, cbErr)
				if err := SleepCtx(ctx, delay); err != nil {
					return err
				}
				continue
			}
		case errors.As(cbErr, &ne):
			if ne.Op == "read" || ne.Op == "write" {
				// possibly transient error
				delay := netWait(attempt)
				slog.WarnContext(ctx, "got network error, sleeping", "op", ne.Op, "error", cbErr, "delay", delay.String())
				tracelogf(ctx, "info", "got network error %s on %q, sleeping %s", cbErr, ne.Op, delay)
				if err := SleepCtx(ctx, delay); err != nil {
					return err
				}
				continue
			}
		}

		return fmt.Errorf("callback error: %w", cbErr)
	}
	return &ErrRetryFailed{Err: lastErr}
}

// SleepCtx waits for d, or until ctx is done, in which case it returns the
// cause of the context cancellation.
func SleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// isRecoverable returns true if the status code is a recoverable error.
func isRecoverable(statusCode int) bool {
	return (statusCode >= http.StatusInternalServerError && statusCode <= 599 && statusCode != 501) || statusCode == 408
}

// cubicWait is the wait time function.  Time is calculated as (x+2)^3 seconds,
// where x is the current attempt number. The maximum wait time is capped at 5
// minutes.
func cubicWait(attempt int) time.Duration {
	x := attempt + 1 // this is to ensure that we sleep at least a second.
	delay := time.Duration(x*x*x) * time.Second
	if delay > maxAllowedWaitTime {
		return maxAllowedWaitTime
	}
	return delay
}

func expWait(attempt int) time.Duration {
	delay := time.Duration(2<<uint(attempt)) * time.Second
	if delay > maxAllowedWaitTime {
		return maxAllowedWaitTime
	}
	return delay
}

func tracelogf(ctx context.Context, category string, format string, a ...any) {
	mu.RLock()
	defer mu.RUnlock()
	trace.Logf(ctx, category, format, a...)
}

// SetMaxAllowedWaitTime sets the maximum time to wait for a transient error.
func SetMaxAllowedWaitTime(d time.Duration) {
	mu.Lock()
	defer mu.Unlock()

	maxAllowedWaitTime = d
}
