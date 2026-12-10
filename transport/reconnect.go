package transport

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/logger"
)

// ConnectionEvent is a change in the state of a streaming connection (see OnConnection).
//
// State is one of "connected" (first connect), "reconnected" (re-opened after a drop,
// subscriptions restored), "disconnected" (the socket dropped; a reconnect follows when
// AutoReconnect is on) and "failed" (unrecoverable, e.g. a new OTP is needed; Err says why and no
// reconnect will happen).
type ConnectionEvent struct {
	State          string
	ReconnectCount int
	Err            error
}

// RejectionKind is why the server refused a connection it had already accepted.
type RejectionKind int

const (
	// RejectionAuth is 401/403: the token is not (or no longer) valid.
	RejectionAuth RejectionKind = iota
	// RejectionRateLimited is 429: more than 10 sockets for this client.
	RejectionRateLimited
	// RejectionTransient is 5xx and anything else: try again later.
	RejectionTransient
)

// BackoffDelayMs is the exponential backoff with jitter, bounded by maxDelayMs so a loop can
// never run hot. attempt is 0 for the first retry; baseMs is the first retry's delay in
// milliseconds; jitter is a uniform random number in [0, 1) that scales the delay into
// [50%, 100%] of the exponential value so many clients do not retry in step. A maxDelayMs <= 0
// means ssi.WSReconnectMaxDelayMs. The result (milliseconds) is at least 50.
func BackoffDelayMs(attempt int, baseMs, maxDelayMs int, jitter float64) int {
	if maxDelayMs <= 0 {
		maxDelayMs = ssi.WSReconnectMaxDelayMs
	}
	if attempt < 0 {
		attempt = 0
	}
	if attempt > 30 {
		attempt = 30
	}
	exponential := math.Min(float64(maxDelayMs), math.Max(float64(baseMs), 0)*math.Pow(2, float64(attempt)))
	if math.IsNaN(jitter) {
		jitter = 0
	}
	jitter = math.Min(math.Max(jitter, 0), 1)
	delay := math.Max(50, math.Round(exponential*(0.5+0.5*jitter)))
	// float64 -> int is undefined above the int range: keep the result finite and non-negative.
	if delay >= float64(math.MaxInt32) {
		return math.MaxInt32
	}
	return int(delay)
}

// ClassifyRejection classifies a {"code","msg"} frame sent when the server refuses a
// connection. retryAfterMs is only set when the frame says so; the frame's retryAfter field is
// in seconds and is converted here. FastConnect.Stream does not send retryAfter (its rejection
// frame is only {"code","msg"}), so retryAfterMs is normally nil and callers use their default
// wait; the field is read only in case a gateway or a later server version adds it.
// "retryAfter" is tried first, then "retry_after"; the first usable value wins. A value that is
// missing, null, unreadable, negative, NaN or infinite is skipped like a missing one. A finite
// value is capped at 1e6 s before the conversion so the int never overflows; the wait itself is
// bounded later by RateLimitWaitMs.
func ClassifyRejection(message map[string]interface{}) (kind RejectionKind, retryAfterMs *int) {
	code := 0
	// A code that is NaN, infinite or outside the int32 range stays 0 (Transient, like an
	// unreadable code): converting such a float to int is implementation-defined in Go.
	if f, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(message["code"])), 64); err == nil &&
		!math.IsNaN(f) && f >= math.MinInt32 && f <= math.MaxInt32 {
		code = int(f)
	}
	for _, key := range []string{"retryAfter", "retry_after"} {
		raw, ok := message[key]
		if !ok || raw == nil {
			continue
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(raw)), 64)
		// NaN fails every comparison, so it is rejected explicitly (int(NaN) is implementation-defined).
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
			continue
		}
		ms := int(math.Round(math.Min(f, 1e6) * 1000))
		retryAfterMs = &ms
		break
	}
	switch code {
	case 401, 403:
		return RejectionAuth, retryAfterMs
	case 429:
		return RejectionRateLimited, retryAfterMs
	}
	return RejectionTransient, retryAfterMs
}

// RateLimitWaitMs is the wait after a 429 in milliseconds: the server's Retry-After clamped to
// [ssi.WSRateLimitBackoffMs, ssi.WSRateLimitMaxWaitMs] (30 s to 3 min). nil or a negative value
// counts as missing and gives the floor. The ceiling keeps a huge retryAfter from stalling the
// stream for days and keeps the later ms-to-time.Duration conversion in range.
func RateLimitWaitMs(retryAfterMs *int) int {
	wait := ssi.WSRateLimitBackoffMs
	if retryAfterMs != nil && *retryAfterMs > wait {
		wait = *retryAfterMs
	}
	if wait > ssi.WSRateLimitMaxWaitMs {
		wait = ssi.WSRateLimitMaxWaitMs
	}
	return wait
}

// MsUntilRefresh is the time in milliseconds until the socket should be re-opened with a fresh
// token. The server only checks the JWT when a socket connects and never closes one whose token
// expires, so the client has to cycle the connection itself. expiresAtMs is the epoch
// millisecond when the credentials stop working (the earlier of access and refresh token); <= 0
// means unknown. ok is false when no expiry is known (never refresh proactively). A leadMs <= 0
// means ssi.WSTokenRefreshLeadMs.
func MsUntilRefresh(expiresAtMs, nowMs int64, leadMs int) (ms int64, ok bool) {
	if expiresAtMs <= 0 {
		return 0, false
	}
	if leadMs <= 0 {
		leadMs = ssi.WSTokenRefreshLeadMs
	}
	if d := expiresAtMs - int64(leadMs) - nowMs; d > 0 {
		return d, true
	}
	return 0, true
}

// expiryEpochMs converts an expiry in epoch seconds (as returned by the expiry provider) to epoch
// milliseconds. ok is false when the value is NaN, infinite, not positive or too large for int64
// once in milliseconds: such an expiry counts as unknown, so the float is never converted out of
// range (that conversion is implementation-defined in Go).
func expiryEpochMs(expiresAtSec float64) (ms int64, ok bool) {
	f := expiresAtSec * 1000
	// float64(math.MaxInt64) is 2^63, one past the int64 range: every float below it fits.
	if math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f >= float64(math.MaxInt64) {
		return 0, false
	}
	return int64(f), true
}

// refreshSpacingMs is how much longer a proactive token refresh must wait so that two in a row
// are at least ssi.WSTokenRefreshMinIntervalMs apart. lastMs and nowMs are read from a monotonic
// clock; refreshed is false until the first proactive refresh since Connect, which is never held.
// The result is in [0, ssi.WSTokenRefreshMinIntervalMs]. A clock that went backwards holds the
// full interval: the refresh is delayed, never skipped, and never by more than the interval.
func refreshSpacingMs(lastMs, nowMs int64, refreshed bool) int64 {
	if !refreshed {
		return 0
	}
	minMs := int64(ssi.WSTokenRefreshMinIntervalMs)
	elapsed := nowMs - lastMs
	switch {
	case elapsed < 0:
		return minMs
	case elapsed >= minMs:
		return 0
	default:
		return minMs - elapsed
	}
}

// refreshWaitMs is how long the stream waits before it next looks at the token expiry, in
// milliseconds. ok is false when the expiry is unknown (see expiryEpochMs; also an expiry below
// 1 ms): no proactive refresh, as before. Otherwise due tells what to do when the wait ends: true
// means re-open the socket with a fresh token (MsUntilRefresh, unchanged); false means the expiry
// is further away than ssi.WSTokenRefreshMaxWaitMs, so the wait is that cap and the expiry is
// checked again afterwards, without reconnecting.
func refreshWaitMs(expiresAtSec float64, nowMs int64, leadMs int) (waitMs int64, due, ok bool) {
	expiresAtMs, known := expiryEpochMs(expiresAtSec)
	if !known {
		return 0, false, false
	}
	ms, known := MsUntilRefresh(expiresAtMs, nowMs, leadMs)
	if !known {
		return 0, false, false
	}
	if ms > ssi.WSTokenRefreshMaxWaitMs {
		return ssi.WSTokenRefreshMaxWaitMs, false, true
	}
	return ms, true, true
}

// SubscriptionBook remembers what was subscribed so it can be re-sent after a reconnect.
// The server does not resume or replay: messages published while the socket was down are lost,
// and only the subscriptions themselves are restored.
//
// Channels and topics are matched without regard to letter case, as the server does, and the
// spelling seen first is kept. An unsubscribe with no topics clears the whole channel, as it does
// on the server. At most replayCap topics are re-sent.
type SubscriptionBook struct {
	mu       sync.Mutex
	channels []string
	topics   map[string][]string
}

// replayCap is how many topics Requests returns at most: the server accepts no more than 100
// subscriptions per connection (all channels together) and rejects the rest.
const replayCap = 100

var bookLog = logger.New("ssi_sdk.transport.subscription_book")

// NewSubscriptionBook starts with nothing subscribed.
func NewSubscriptionBook() *SubscriptionBook {
	return &SubscriptionBook{topics: map[string][]string{}}
}

// channelKey returns the spelling under which channel is stored (case-insensitive).
func (b *SubscriptionBook) channelKey(channel string) (string, bool) {
	for _, c := range b.channels {
		if strings.EqualFold(c, channel) {
			return c, true
		}
	}
	return "", false
}

func (b *SubscriptionBook) dropChannel(key string) {
	delete(b.topics, key)
	for i, c := range b.channels {
		if c == key {
			b.channels = append(b.channels[:i:i], b.channels[i+1:]...)
			break
		}
	}
}

// containsFold reports whether list holds s, ignoring letter case.
func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// Record applies an outgoing subscribe/unsubscribe request to the book (others are ignored).
// An unsubscribe whose topics are missing or empty forgets the whole channel.
func (b *SubscriptionBook) Record(request map[string]interface{}) {
	method := strings.ToLower(fmt.Sprint(request["method"]))
	channel, ok := request["channel"].(string)
	if !ok {
		return
	}
	rawTopics := request["topics"]
	topics, okTopics := topicsOf(rawTopics)
	unsubscribeAll := method == "unsubscribe" && (rawTopics == nil || (okTopics && len(topics) == 0))
	if !okTopics && !unsubscribeAll {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch method {
	case "subscribe":
		key, exists := b.channelKey(channel)
		if !exists {
			key = channel
			b.channels = append(b.channels, key)
		}
		for _, t := range topics {
			if !containsFold(b.topics[key], t) {
				b.topics[key] = append(b.topics[key], t)
			}
		}
	case "unsubscribe":
		key, exists := b.channelKey(channel)
		if !exists {
			return
		}
		if unsubscribeAll {
			b.dropChannel(key)
			return
		}
		current := b.topics[key]
		kept := current[:0:0]
		for _, t := range current {
			if !containsFold(topics, t) {
				kept = append(kept, t)
			}
		}
		if len(kept) == 0 {
			b.dropChannel(key)
		} else {
			b.topics[key] = kept
		}
	}
}

// Requests is one subscribe request per channel that has topics, ready to send again. It holds
// at most replayCap topics in all (first remembered first); when more are remembered it logs a
// warning with the two counts and leaves the rest out.
func (b *SubscriptionBook) Requests() []map[string]interface{} {
	b.mu.Lock()
	var out []map[string]interface{}
	remembered, left := 0, replayCap
	for _, channel := range b.channels {
		topics := b.topics[channel]
		remembered += len(topics)
		if len(topics) == 0 || left <= 0 {
			continue
		}
		if len(topics) > left {
			topics = topics[:left]
		}
		left -= len(topics)
		out = append(out, map[string]interface{}{
			"method":  "subscribe",
			"channel": channel,
			"topics":  append([]string{}, topics...),
		})
	}
	b.mu.Unlock()
	if remembered > replayCap {
		// Counts only: topic names can carry an account number.
		bookLog.Info("Warning: %d subscriptions remembered; re-sending only the first %d (the server's per-connection limit)", remembered, replayCap)
	}
	return out
}

// Clear forgets everything (the caller is done with the connection).
func (b *SubscriptionBook) Clear() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.channels = nil
	b.topics = map[string][]string{}
}
