package transport

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
)

// Automatic retry of REST GET requests. Only transient failures are retried: HTTP 502/503/504,
// network-level connection errors and request timeouts. Never a 4xx, a 500, a 429 (it has its own
// wait in Do) or a call whose context was cancelled. All three kinds share one budget,
// Config.MaxGetRetries.

const (
	retryBaseDelayMs     int64 = 500
	retryMaxStepDelayMs  int64 = 5_000
	retryMaxTotalDelayMs int64 = 15_000
	retryMaxRetryAfterMs int64 = 10_000

	// A Retry-After above this many seconds is a bad value and is ignored (not clamped).
	retryIgnoreAfterSeconds int64 = 86_400

	retryMaxExponent = 10
	retryJitterFrac  = 0.25
)

type retryKind int

const (
	retryTimeout retryKind = iota + 1
	retryServerStatus
	retryConnection
)

// retryCause is why one attempt may be replayed. retryAfterMs is a valid Retry-After (0 = none).
type retryCause struct {
	kind         retryKind
	status       int
	retryAfterMs int64
}

func isRetryableStatus(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// isSafeMethod is decided on the real HTTP method of the request: GET and HEAD only.
func isSafeMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// classifyRetry says whether a failed attempt may be replayed, and why. A user cancellation or an
// exhausted user deadline (ctx.Err() != nil) is never retried. It never panics; an error it does
// not recognise is not retried.
func classifyRetry(ctx context.Context, err error, safeMethod bool, now time.Time) (retryCause, bool) {
	if err == nil || ctx.Err() != nil {
		return retryCause{}, false
	}
	var api *ssi.APIError
	if errors.As(err, &api) {
		if safeMethod && isRetryableStatus(api.StatusCode) {
			return retryCause{kind: retryServerStatus, status: api.StatusCode,
				retryAfterMs: retryAfterFromHeaders(api.Headers, now)}, true
		}
		return retryCause{}, false
	}
	var sdkErr *ssi.SSIError
	if errors.As(err, &sdkErr) {
		return retryCause{}, false
	}
	if isTimeoutError(err) {
		return retryCause{kind: retryTimeout}, true
	}
	if safeMethod && isConnectionError(err) {
		return retryCause{kind: retryConnection}, true
	}
	return retryCause{}, false
}

// isConnectionError is a network-level failure with no HTTP response: connection refused or
// reset, DNS failure, a connection closed before a response. TLS and certificate failures are not
// transient and are not retried.
func isConnectionError(err error) bool {
	if isTLSError(err) {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func isTLSError(err error) bool {
	var certVerify *tls.CertificateVerificationError
	var unknownAuth x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	return errors.As(err, &certVerify) || errors.As(err, &unknownAuth) || errors.As(err, &hostname) ||
		errors.As(err, &invalid) || errors.As(err, &record) || errors.As(err, &alert)
}

// retryBackoffMs is min(5 s, 500 ms * 2^(retry-1)) plus up to 25% jitter, never above 5 s.
// retryNumber starts at 1; jitter01 is in [0, 1] (not a security value). The exponent is capped
// before the shift, so it cannot overflow.
func retryBackoffMs(retryNumber int, jitter01 float64) int64 {
	exp := clampInt(retryNumber, 1, retryMaxExponent+1) - 1 // clamp BEFORE the subtraction: MinInt-1 would wrap
	step := minInt64(retryMaxStepDelayMs, retryBaseDelayMs<<uint(exp))
	if math.IsNaN(jitter01) || jitter01 < 0 {
		jitter01 = 0
	} else if jitter01 > 1 {
		jitter01 = 1
	}
	jitter := int64(float64(step) * retryJitterFrac * jitter01)
	return minInt64(retryMaxStepDelayMs, step+jitter)
}

// retryTimeoutBackoffMs is the existing Config.RetryDelayMs * 2^(retry-1), now capped per step.
func retryTimeoutBackoffMs(retryDelayMs int, retryNumber int) int64 {
	if retryDelayMs <= 0 {
		return 0
	}
	// A base already at the cap stays at the cap; shifting a huge base would overflow int64.
	if int64(retryDelayMs) >= retryMaxStepDelayMs {
		return retryMaxStepDelayMs
	}
	exp := clampInt(retryNumber, 1, retryMaxExponent+1) - 1 // clamp BEFORE the subtraction: MinInt-1 would wrap
	return minInt64(retryMaxStepDelayMs, int64(retryDelayMs)<<uint(exp))
}

// retryAfterFromHeaders is a valid Retry-After in milliseconds, clamped to 10 s; 0 when absent or
// bad (negative, zero, in the past, above one day, not parseable), in which case the backoff is
// used. It accepts whole seconds or an HTTP date.
func retryAfterFromHeaders(headers map[string]string, now time.Time) int64 {
	raw, ok := headers[http.CanonicalHeaderKey(HeaderRetryAfter)]
	if !ok {
		return 0
	}
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > 64 {
		return 0
	}
	var seconds int64
	if isASCIIDigits(value) {
		if len(value) > 10 {
			return 0
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0
		}
		seconds = n
	} else if date, err := http.ParseTime(value); err == nil {
		delta := date.Sub(now)
		if delta <= 0 || delta.Seconds() > float64(retryIgnoreAfterSeconds) {
			return 0
		}
		seconds = int64(math.Ceil(delta.Seconds()))
	} else {
		return 0
	}
	if seconds <= 0 || seconds > retryIgnoreAfterSeconds {
		return 0
	}
	return minInt64(seconds*1000, retryMaxRetryAfterMs)
}

func isASCIIDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

// retryBudget is the retry bookkeeping of ONE logical request. It is shared across the 429 wait
// loop in Do, so the limit covers the whole request while a 429 wait itself is never counted. It
// is not shared between requests or goroutines, so it needs no lock.
type retryBudget struct {
	maxTotal        int
	maxTimeouts     int
	allowNonTimeout bool
	retryDelayMs    int
	jitter          func() float64
	used            int
	timeouts        int
	waitedMs        int64
}

// newRetryBudget: for GET/HEAD every kind shares maxGetRetries (timeout retries are also capped by
// maxTimeoutRetries, Config.MaxRetries). Another method gets timeout replays only, and only when
// the caller forced a retry (Request.Retry), as before. allowed=false (an explicit Retry=false, or
// a non-GET without force) gives an empty budget.
func newRetryBudget(safeMethod, allowed bool, maxGetRetries, maxTimeoutRetries, retryDelayMs int, jitter func() float64) *retryBudget {
	b := &retryBudget{retryDelayMs: retryDelayMs, jitter: jitter, allowNonTimeout: safeMethod}
	if !allowed {
		return b
	}
	timeouts := maxTimeoutRetries
	if timeouts < 0 {
		timeouts = 0
	}
	if safeMethod {
		b.maxTotal = clampInt(maxGetRetries, 0, ssi.MaxAllowedGetRetries)
	} else {
		b.maxTotal = clampInt(timeouts, 0, ssi.MaxAllowedGetRetries)
	}
	b.maxTimeouts = clampInt(timeouts, 0, b.maxTotal)
	return b
}

// take uses one retry and returns the wait in milliseconds, or ok=false when none is left.
func (b *retryBudget) take(cause retryCause) (waitMs int64, ok bool) {
	if b.used >= b.maxTotal {
		return 0, false
	}
	if cause.kind == retryTimeout {
		if b.timeouts >= b.maxTimeouts {
			return 0, false
		}
	} else if !b.allowNonTimeout {
		return 0, false
	}
	remaining := retryMaxTotalDelayMs - b.waitedMs
	if remaining <= 0 {
		return 0, false
	}
	var wait int64
	switch {
	case cause.kind == retryTimeout:
		wait = retryTimeoutBackoffMs(b.retryDelayMs, b.timeouts+1)
	case cause.retryAfterMs > 0:
		wait = cause.retryAfterMs
	default:
		wait = retryBackoffMs(b.used+1, b.jitter())
	}
	if wait < 0 {
		wait = 0
	}
	if wait > remaining {
		wait = remaining
	}
	b.used++
	if cause.kind == retryTimeout {
		b.timeouts++
	}
	b.waitedMs += wait
	return wait, true
}

// sleepCtx waits d, or returns ctx.Err() as soon as ctx is done. It holds no lock.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
