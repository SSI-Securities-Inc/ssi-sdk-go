package ssisdk

import (
	"fmt"
	"strings"
)

// Config holds configuration for the SSI FastConnect SDK.
//
// APIURL, StreamingURL, TradingAPIDomain and TradingWSDomain fall back to their defaults when
// left blank. Clients never mutate the Config they are given: they work on a normalized copy
// (see Normalized), so one Config can be shared between clients.
type Config struct {
	ClientID     string
	APIURL       string
	StreamingURL string
	// TradingAPIDomain is the host of the trading REST API (orders, FCO, account, portfolio).
	// While it stays at the default it follows APIURL. A bare host[:port] gets https://.
	// Auth and market data always use APIURL.
	TradingAPIDomain string
	// TradingWSDomain is the trading WebSocket (default
	// wss://api.ssi.com.vn/ws/v3/trading). A bare host[:port] gets wss:// and /ws/v3/trading.
	TradingWSDomain string
	APIKey          string
	APISecret       string
	PrivateKey      string
	// TimeoutMs is the HTTP request timeout and the WebSocket handshake timeout, in milliseconds.
	TimeoutMs int
	// MaxRetries caps the retries after a request timeout. For a GET the retries are also limited
	// by MaxGetRetries (they share one budget).
	MaxRetries int
	// MaxGetRetries is how many times a REST GET is retried after the first call when the failure
	// looks transient: HTTP 502/503/504, a network-level connection error or a request timeout.
	// The default (NewConfig) is DefaultMaxGetRetries (3), so a GET makes at most 4 calls. 0 turns
	// the automatic GET retry off (timeouts included); the valid range is 0 to
	// MaxAllowedGetRetries (10), see ValidateMaxGetRetries. A bad value is refused with a
	// *ValidationError by the first request of the client, which sends nothing.
	//
	// POST, PUT, DELETE and PATCH (orders, transfers, authentication) are never retried, nor is
	// any 4xx, 500 or 429 (429 keeps its own wait), nor a call whose context was cancelled. The
	// wait grows from 0.5 s with jitter (at most 5 s per retry and 15 s in total); a valid
	// Retry-After on 502/503/504 is honoured up to 10 s.
	//
	// Set it on a Config from NewConfig. A Config built as a bare struct literal has the zero
	// value 0, which means "off", like its other zero numeric settings.
	MaxGetRetries int
	// RetryDelayMs is the first retry delay in milliseconds; it doubles on every further retry
	// (at most 5 s per retry).
	RetryDelayMs int
	// RateLimitPerSecond is the caller's own ceiling (0 = unlimited). The server's advertised
	// limit can only lower it.
	RateLimitPerSecond int
	LogLevel           string
	// MaxBatchOrders is the most orders in one batch request. The SDK default is 20 (the
	// MaxBatchOrders constant). The server's own limit is set per environment: the server code
	// defaults to 50 and the production value is not confirmed. Bigger batches are refused
	// locally, so raise this value if the server allows more.
	MaxBatchOrders int
	Proxy          string
	// UserAgent is an optional User-Agent for HTTP requests and order payloads.
	UserAgent string
	// AcceptLanguage is an optional language tag sent as the Accept-Language header of REST
	// requests (not on WebSockets). Empty (the default) sends no header. The server answers in
	// Vietnamese when the value contains "vi" and in English otherwise, so "vi" and "en" are
	// the useful values; 403 (missing scope) and 429 messages are always English. It must be one
	// language tag: ASCII letters, digits and "-" only, at most 35 characters (see
	// ValidateAcceptLanguage). A bad value is refused with a *ValidationError by the first
	// request of the client, which sends nothing.
	AcceptLanguage string
	// AutoReconnect re-opens a dropped streaming socket automatically. NewConfig sets it true.
	AutoReconnect bool
	// OTPPollIntervalMs is the time between Smart OTP approval polls, in milliseconds.
	OTPPollIntervalMs int
	// OTPPollMaxWaitMs is the total time to keep polling for Smart OTP approval, in milliseconds.
	OTPPollMaxWaitMs int
}

// NewConfig creates a new Config with default values.
func NewConfig(clientID string) *Config {
	return &Config{
		ClientID:           clientID,
		APIURL:             DefaultAPIURL,
		StreamingURL:       DefaultStreamingURL,
		TradingAPIDomain:   DefaultTradingAPIDomain,
		TradingWSDomain:    DefaultTradingWSDomain,
		TimeoutMs:          DefaultTimeoutMs,
		MaxRetries:         DefaultMaxRetries,
		MaxGetRetries:      DefaultMaxGetRetries,
		RetryDelayMs:       DefaultRetryDelayMs,
		RateLimitPerSecond: DefaultRateLimitPerSecond,
		LogLevel:           "INFO",
		MaxBatchOrders:     MaxBatchOrders,
		AutoReconnect:      true,
		OTPPollIntervalMs:  DefaultOTPPollIntervalMs,
		OTPPollMaxWaitMs:   DefaultOTPPollMaxWaitMs,
	}
}

const (
	// DefaultMaxGetRetries is the default of Config.MaxGetRetries: retries after the first call,
	// so a GET makes at most 4 calls.
	DefaultMaxGetRetries = 3
	// MaxAllowedGetRetries is the largest Config.MaxGetRetries accepted.
	MaxAllowedGetRetries = 10
)

// ValidateMaxGetRetries checks a Config.MaxGetRetries value: 0 (retry off) to
// MaxAllowedGetRetries. The error is a *ValidationError with a fixed message that never contains
// the value.
func ValidateMaxGetRetries(n int) error {
	if n < 0 || n > MaxAllowedGetRetries {
		return NewValidationError("MaxGetRetries must be between 0 and 10")
	}
	return nil
}

// MaxAcceptLanguageLength is the longest AcceptLanguage accepted (the BCP 47 tag length limit).
const MaxAcceptLanguageLength = 35

// ValidateAcceptLanguage checks a Config.AcceptLanguage value. The empty string is valid (no
// header is sent). Otherwise the value must be one language tag: ASCII letters, digits and "-",
// at most MaxAcceptLanguageLength characters. Control characters, line breaks, spaces, ",", ";",
// "=" and everything else are refused, so the value cannot inject another header or turn into a
// list with q-values. The error is a *ValidationError and never contains the value.
func ValidateAcceptLanguage(tag string) error {
	if tag == "" {
		return nil
	}
	if len(tag) > MaxAcceptLanguageLength {
		return NewValidationError(fmt.Sprintf("AcceptLanguage is too long (max %d characters)", MaxAcceptLanguageLength))
	}
	for i := 0; i < len(tag); i++ {
		b := tag[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' {
			continue
		}
		return NewValidationError("AcceptLanguage must be a single language tag of ASCII letters, digits and '-' (for example \"vi\" or \"en-US\")")
	}
	return nil
}

// Normalized returns a copy of c with blank endpoints and invalid numeric settings replaced by
// their defaults. c itself is never modified.
func (c *Config) Normalized() *Config {
	n := *c
	if strings.TrimSpace(n.APIURL) == "" {
		n.APIURL = DefaultAPIURL
	}
	if strings.TrimSpace(n.StreamingURL) == "" {
		n.StreamingURL = DefaultStreamingURL
	}
	if strings.TrimSpace(n.TradingAPIDomain) == "" {
		n.TradingAPIDomain = DefaultTradingAPIDomain
	}
	if strings.TrimSpace(n.TradingWSDomain) == "" {
		n.TradingWSDomain = DefaultTradingWSDomain
	}
	if n.MaxBatchOrders < 1 {
		n.MaxBatchOrders = MaxBatchOrders
	}
	if n.OTPPollIntervalMs <= 0 {
		n.OTPPollIntervalMs = DefaultOTPPollIntervalMs
	}
	if n.OTPPollMaxWaitMs <= 0 {
		n.OTPPollMaxWaitMs = DefaultOTPPollMaxWaitMs
	}
	return &n
}

// TradingAPIURL is the base URL of the trading REST API: TradingAPIDomain, or APIURL when that
// is empty or still the default (so it follows APIURL).
//
// A bare host or host:port becomes https://host; a value with http:// or https:// keeps its
// scheme. Any path or trailing slash is dropped. Another scheme is a ValidationError.
func (c *Config) TradingAPIURL() (string, error) {
	value := strings.TrimSpace(c.TradingAPIDomain)
	apiURL := strings.TrimRight(c.APIURL, "/")
	if apiURL == "" {
		apiURL = DefaultAPIURL
	}
	if value == "" || strings.TrimRight(value, "/") == DefaultTradingAPIDomain {
		return apiURL, nil
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	parts := strings.SplitN(value, "://", 2)
	scheme := strings.ToLower(parts[0])
	if scheme != "http" && scheme != "https" {
		return "", NewValidationError(fmt.Sprintf("TradingAPIDomain must be http(s), got '%s://'", parts[0]))
	}
	host := strings.SplitN(parts[1], "/", 2)[0]
	return scheme + "://" + host, nil
}

// TradingWSURL is the trading WebSocket URL built from TradingWSDomain (always wss:// for a
// bare host). A value that already has a scheme is used as is; the path is appended only when
// the value has none.
func (c *Config) TradingWSURL() string {
	value := strings.TrimRight(strings.TrimSpace(c.TradingWSDomain), "/")
	if value == "" {
		value = DefaultTradingWSDomain
	}
	if !strings.Contains(value, "://") {
		value = "wss://" + value
	}
	rest := value[strings.Index(value, "://")+3:]
	if !strings.Contains(rest, "/") {
		value += TradingWSPath
	}
	return value
}

func maskSecret(s string) string {
	if s == "" {
		return `""`
	}
	return "***"
}

// String never prints APISecret or PrivateKey (and shows APIKey only as set/unset).
func (c Config) String() string {
	return fmt.Sprintf(
		"Config{ClientID:%q APIURL:%q StreamingURL:%q TradingAPIDomain:%q TradingWSDomain:%q "+
			"APIKey:%s APISecret:%s PrivateKey:%s TimeoutMs:%d MaxRetries:%d RetryDelayMs:%d "+
			"RateLimitPerSecond:%d LogLevel:%q MaxBatchOrders:%d Proxy:%s UserAgent:%q "+
			"AutoReconnect:%v OTPPollIntervalMs:%d OTPPollMaxWaitMs:%d}",
		c.ClientID, c.APIURL, c.StreamingURL, c.TradingAPIDomain, c.TradingWSDomain,
		maskSecret(c.APIKey), maskSecret(c.APISecret), maskSecret(c.PrivateKey),
		c.TimeoutMs, c.MaxRetries, c.RetryDelayMs, c.RateLimitPerSecond, c.LogLevel,
		c.MaxBatchOrders, maskSecret(c.Proxy), c.UserAgent, c.AutoReconnect,
		c.OTPPollIntervalMs, c.OTPPollMaxWaitMs,
	)
}

// GoString keeps %#v from leaking secrets as well.
func (c Config) GoString() string { return c.String() }
