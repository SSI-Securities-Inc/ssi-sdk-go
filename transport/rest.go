package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/httplog"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/logger"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/ratelimit"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/redact"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/util"
)

var restLog = logger.New("ssi_sdk.transport.rest")

const (
	HeaderContentType   = ssi.HeaderContentType
	HeaderAccept        = ssi.HeaderAccept
	HeaderAuthorization = ssi.HeaderAuthorization
	HeaderRetryAfter    = ssi.HeaderRetryAfter
	HeaderSignature     = ssi.HeaderSignature
	HeaderUserAgent     = ssi.HeaderUserAgent
	DefaultUserAgent    = ssi.DefaultUserAgent
	ContentTypeJSON     = ssi.ContentTypeJSON
	AuthSchemeBearer    = ssi.AuthSchemeBearer

	httpStatusUnauthorized   = 401
	httpStatusForbidden      = 403
	httpStatusRateLimit      = 429
	httpStatusNoContent      = 204
	httpStatusErrorThreshold = 400
)

// HeaderAcceptLanguage is defined here (not in constant.go) and is sent only when
// Config.AcceptLanguage is set.
const HeaderAcceptLanguage = "Accept-Language"

// RateLimitInfo holds the last X-RateLimit-Limit / X-RateLimit-Remaining the server sent
// (nil when the header was absent).
type RateLimitInfo struct {
	Limit     *int
	Remaining *int
}

// Request describes one REST call.
type Request struct {
	Method string
	Path   string
	Params map[string]string
	// Query carries repeated query keys (for example several processStatus values); it is merged
	// with Params.
	Query   url.Values
	JSON    map[string]interface{}
	Content []byte
	Headers map[string]string
	// Retry controls replay after a timeout. nil means GET only: a timed-out POST/PUT/DELETE
	// may already have been processed (an order, an OTP), so replaying it is not safe.
	Retry *bool
}

// RestClient is the HTTP client for SSI REST API. It is safe for concurrent use.
type RestClient struct {
	config      *ssi.Config
	rateLimiter *ratelimit.Limiter
	client      *http.Client
	headers     map[string]string
	initErr     error
	mu          sync.Mutex
	rateInfo    RateLimitInfo
	// sleep and jitter are the wait and the backoff jitter of GET retries. They are unexported
	// injection points for tests (no real waiting); jitter is not a security value.
	sleep  func(ctx context.Context, d time.Duration) error
	jitter func() float64
}

// NewRestClient builds a client from a normalized copy of config (the caller's Config is never
// mutated).
func NewRestClient(config *ssi.Config) *RestClient {
	cfg := config.Normalized()
	logger.SetLevelFromString(cfg.LogLevel)
	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     120 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		ForceAttemptHTTP2:   true,
		DisableCompression:  true,
	}
	var initErr error
	if cfg.Proxy != "" {
		proxyURL, err := url.Parse(cfg.Proxy)
		if err != nil || proxyURL.Host == "" {
			// Fail closed: never fall back to a direct connection when a proxy was requested.
			initErr = ssi.NewValidationError("Proxy is not a valid URL")
		} else {
			transport.Proxy = http.ProxyURL(proxyURL)
		}
	}
	ua := cfg.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	headers := map[string]string{
		HeaderContentType: ContentTypeJSON,
		HeaderAccept:      ContentTypeJSON,
		HeaderUserAgent:   ua,
	}
	if err := ssi.ValidateAcceptLanguage(cfg.AcceptLanguage); err != nil {
		// Fail closed: a bad value is never sent (it could inject a header); every call returns it.
		if initErr == nil {
			initErr = err
		}
	} else if cfg.AcceptLanguage != "" {
		headers[HeaderAcceptLanguage] = cfg.AcceptLanguage
	}
	if err := ssi.ValidateMaxGetRetries(cfg.MaxGetRetries); err != nil {
		// Fail closed: an out-of-range retry count is refused, not clamped; every call returns it.
		if initErr == nil {
			initErr = err
		}
	}
	if err := ssi.ValidateDownloadHosts(cfg.DownloadHosts); err != nil {
		// Fail closed: a bad host list is refused, not trimmed; every call returns it.
		if initErr == nil {
			initErr = err
		}
	}
	return &RestClient{
		sleep:       sleepCtx,
		jitter:      rand.Float64,
		config:      cfg,
		rateLimiter: ratelimit.New(cfg.RateLimitPerSecond),
		initErr:     initErr,
		client: &http.Client{
			Timeout:   time.Duration(cfg.TimeoutMs) * time.Millisecond,
			Transport: transport,
		},
		headers: headers,
	}
}

// Config returns the normalized configuration this client was built with.
func (c *RestClient) Config() *ssi.Config { return c.config }

// PrivateKey returns the configured private key used for signing requests.
func (c *RestClient) PrivateKey() string { return c.config.PrivateKey }

// RateLimit returns the last quota numbers the server reported.
func (c *RestClient) RateLimit() RateLimitInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rateInfo
}

func (c *RestClient) SetAuthHeader(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.headers[HeaderAuthorization] = AuthSchemeBearer + token
}

// ClearAuthHeader drops the bearer token so a dead token is no longer sent.
func (c *RestClient) ClearAuthHeader() {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.headers, HeaderAuthorization)
}

// route returns the base URL for path: the trading host for trading/account paths (it equals
// APIURL unless Config.TradingAPIDomain points elsewhere), otherwise APIURL.
func route(cfg *ssi.Config, path string) (string, error) {
	for _, prefix := range ssi.TradingAPIPathPrefixes {
		if strings.HasPrefix(path, prefix) {
			return cfg.TradingAPIURL()
		}
	}
	return strings.TrimRight(cfg.APIURL, "/"), nil
}

func headerInt(h http.Header, name string) *int {
	v := strings.TrimSpace(h.Get(name))
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return nil
	}
	return &n
}

// retryAfterMs parses Retry-After (delta-seconds on the wire) into milliseconds; an HTTP-date
// or garbage yields nil.
func retryAfterMs(v string) *int {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	ms := int(math.Round(math.Min(f, 1e6) * 1000))
	return &ms
}

// serverCode returns the server's "code" from a {code, msg} body.
func serverCode(body map[string]interface{}) (num int, text string, ok bool) {
	if body == nil || body["code"] == nil {
		return 0, "", false
	}
	raw := body["code"]
	if n := util.ToOptInt(raw); n != nil {
		return *n, strconv.Itoa(*n), true
	}
	return 0, util.ToStr(raw), true
}

// serverMessage returns the server's msg/message. A raw body that is not a {code, msg} object
// is never echoed: it could carry anything.
func serverMessage(body map[string]interface{}) string {
	for _, key := range []string{"msg", "message"} {
		if v, ok := body[key]; ok && v != nil {
			if s := util.ToStr(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func flatHeaders(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	return redact.Redact(out).(map[string]string)
}

// errorFor builds the error for a non-2xx response (or a 2xx {code, msg} failure). The message
// carries only the server's code and msg, never the raw body or URL.
func errorFor(resp *http.Response, body map[string]interface{}) error {
	status := resp.StatusCode
	num, codeText, hasCode := serverCode(body)
	detail := serverMessage(body)
	message := fmt.Sprintf("API error %d", status)
	if hasCode {
		message += " [" + codeText + "]"
	}
	if detail != "" {
		message += ": " + detail
	}
	shown := strconv.Itoa(status)
	if hasCode {
		shown = codeText
	}
	var safeBody map[string]interface{}
	if body != nil {
		safeBody = redact.RedactMap(body)
	}
	headers := flatHeaders(resp.Header)

	switch {
	case status == httpStatusRateLimit:
		rl := ssi.NewRateLimitError(message, retryAfterMs(resp.Header.Get(HeaderRetryAfter)))
		rl.Code = shown
		rl.ResponseBody = safeBody
		rl.Headers = headers
		rl.Limit = headerInt(resp.Header, ssi.HeaderRateLimitLimit)
		rl.Remaining = headerInt(resp.Header, ssi.HeaderRateLimitRemaining)
		return rl
	case status == httpStatusUnauthorized || status == httpStatusForbidden:
		if hasCode && ssi.SmartOTPTerminalCodes[num] {
			e := ssi.NewSmartOTPRejectedError(message, shown, status, safeBody)
			e.Headers = headers
			return e
		}
		if status == httpStatusForbidden {
			e := ssi.NewForbiddenError(message, shown, status, safeBody)
			e.Headers = headers
			return e
		}
		e := ssi.NewAuthenticationError(message, shown, status, safeBody)
		e.Headers = headers
		return e
	case status == ssi.HTTPStatusConflict:
		e := ssi.NewDuplicateRequestError(message, shown, safeBody)
		e.Headers = headers
		return e
	}
	e := ssi.NewAPIError(message, shown, status, safeBody)
	e.Headers = headers
	return e
}

// handleResponse parses and validates an HTTP response. Order matters: a pending Smart OTP
// arrives as HTTP 202 (not an error status), and a failure can arrive as HTTP 200 with a
// {code, msg} body. An empty result is {"code": 204, ...} (see util.IsNoContent).
func (c *RestClient) handleResponse(resp *http.Response, trace *httplog.Trace) (map[string]interface{}, error) {
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		if trace != nil {
			debugLine(trace.FailureLine("read error"))
		}
		return nil, ssi.NewAPIError("failed to read response body", strconv.Itoa(resp.StatusCode), resp.StatusCode, nil)
	}

	c.observeRateLimit(resp)
	if trace != nil {
		debugLine(trace.ResponseLine(resp.StatusCode, resp.Header, raw))
	}

	var body map[string]interface{}
	var arr []interface{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			body = nil
			if err2 := json.Unmarshal(raw, &arr); err2 != nil {
				arr = nil
			}
		}
	}

	if resp.StatusCode >= httpStatusErrorThreshold {
		return nil, errorFor(resp, body)
	}
	if resp.StatusCode == httpStatusNoContent {
		return map[string]interface{}{}, nil
	}

	if resp.StatusCode == ssi.SmartOTPPendingStatus && body != nil {
		if num, _, ok := serverCode(body); ok && num == ssi.SmartOTPPendingCode {
			e := ssi.NewSmartOTPPendingError(
				fmt.Sprintf("Smart OTP approval pending [%d]: %s", ssi.SmartOTPPendingCode, serverMessage(body)),
				strconv.Itoa(ssi.SmartOTPPendingCode), resp.StatusCode, redact.RedactMap(body))
			e.Headers = flatHeaders(resp.Header)
			return nil, e
		}
	}
	if body == nil {
		if arr != nil {
			// A JSON array body is wrapped so callers receive {"data": [...]}.
			return map[string]interface{}{"data": arr}, nil
		}
		e := ssi.NewAPIError(fmt.Sprintf("API returned a non-JSON body (HTTP %d)", resp.StatusCode),
			strconv.Itoa(resp.StatusCode), resp.StatusCode, nil)
		e.Headers = flatHeaders(resp.Header)
		return nil, e
	}
	_, hasMsg := body["msg"]
	_, hasMessage := body["message"]
	if hasMsg || hasMessage {
		if num := util.ToOptInt(body["code"]); num != nil && *num != 200 && *num != 204 {
			return nil, errorFor(resp, body)
		}
	}
	return body, nil
}

// observeRateLimit follows the server's quota headers: never exceed X-RateLimit-Limit per
// second, and rest for a second when X-RateLimit-Remaining hits 0.
func (c *RestClient) observeRateLimit(resp *http.Response) {
	info := RateLimitInfo{
		Limit:     headerInt(resp.Header, ssi.HeaderRateLimitLimit),
		Remaining: headerInt(resp.Header, ssi.HeaderRateLimitRemaining),
	}
	c.mu.Lock()
	c.rateInfo = info
	c.mu.Unlock()
	if info.Limit != nil {
		c.rateLimiter.Cap(*info.Limit)
	}
	if info.Remaining != nil && *info.Remaining == 0 {
		c.rateLimiter.PauseMs(1000)
	}
}

func (c *RestClient) once(ctx context.Context, req Request, baseURL string) (map[string]interface{}, error) {
	reqURL := baseURL + req.Path
	if len(req.Params) > 0 || len(req.Query) > 0 {
		q := url.Values{}
		for k, vs := range req.Query {
			for _, v := range vs {
				q.Add(k, v)
			}
		}
		for k, v := range req.Params {
			q.Set(k, v)
		}
		reqURL += "?" + q.Encode()
	}

	var bodyBytes []byte
	if req.Content != nil {
		bodyBytes = req.Content
	} else if req.JSON != nil {
		b, err := json.Marshal(req.JSON)
		if err != nil {
			return nil, ssi.NewValidationError("request body cannot be encoded as JSON")
		}
		bodyBytes = b
	}
	var bodyReader io.Reader
	if bodyBytes != nil {
		bodyReader = bytes.NewReader(bodyBytes)
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.Method, reqURL, bodyReader)
	if err != nil {
		return nil, ssi.NewValidationError("invalid request")
	}

	c.mu.Lock()
	for k, v := range c.headers {
		httpReq.Header.Set(k, v)
	}
	c.mu.Unlock()
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}

	var trace *httplog.Trace
	if restLog.DebugEnabled() {
		trace = httplog.Begin(ctx, req.Method, req.Path, false)
		debugLine(trace.RequestLine(httpReq.URL.RawQuery, httpReq.Header, bodyBytes))
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		if trace != nil {
			debugLine(trace.FailureLine(requestFailureKind(err)))
		}
		if p, ok := urlSensitivePath(req.Path); ok {
			// The cause can name the target (address, redirect location): log its kind only.
			restLog.Error("[%s] %s -> error: %s", req.Method, p, requestFailureKind(err))
			return nil, err
		}
		// url.Error embeds the full URL (query string included): log the cause only.
		var ue *url.Error
		if errors.As(err, &ue) {
			restLog.Error("[%s] %s -> error: %v", req.Method, req.Path, ue.Err)
		} else {
			restLog.Error("[%s] %s -> error: %v", req.Method, req.Path, err)
		}
		return nil, err
	}
	return c.handleResponse(resp, trace)
}

// debugLine prints a line built by httplog (already masked); an empty line is not printed.
func debugLine(line string) {
	if line != "" {
		restLog.Debug("%s", line)
	}
}

func isTimeoutError(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// urlSensitivePath tells the requests whose URL carries query data that must not reach an error or
// a log line: the file list (data/file) and the download link. It returns the fixed path to show.
func urlSensitivePath(path string) (string, bool) {
	switch path {
	case dataFilePath, downloadPath:
		return path, true
	}
	return "", false
}

// requestFailureKind names a transport failure in a few fixed words (no URL, address or host).
func requestFailureKind(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case isTLSError(err):
		return "TLS verification error"
	case isTimeoutError(err) || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "connection error"
}

// requestFailedError replaces a *url.Error (which prints the full URL, query string included) for a
// request in urlSensitivePath. Its text is fixed. The cause is NOT kept: Unwrap and As do not
// reach it, so nothing in the chain prints a URL. What callers relied on is kept by value:
// errors.Is for the sentinels and the errno that the cause matched, and net.Error's Timeout.
type requestFailedError struct {
	msg       string
	sentinels []error
	errno     error
	timeout   bool
	temporary bool
}

func (e *requestFailedError) Error() string   { return e.msg }
func (e *requestFailedError) Timeout() bool   { return e.timeout }
func (e *requestFailedError) Temporary() bool { return e.temporary }

// Is reports the sentinels (and errno) that the replaced cause matched.
func (e *requestFailedError) Is(target error) bool {
	for _, s := range e.sentinels {
		if s == target {
			return true
		}
	}
	return e.errno != nil && errors.Is(e.errno, target)
}

// failureSentinels are the values errors.Is could match on the replaced cause.
var failureSentinels = []error{
	context.Canceled, context.DeadlineExceeded, os.ErrDeadlineExceeded,
	io.EOF, io.ErrUnexpectedEOF, net.ErrClosed,
}

// withoutRequestURL replaces a *url.Error found in err by a requestFailedError for method and the
// fixed path. Any other error is returned as it is (it carries the server's code and msg, no URL).
func withoutRequestURL(method, path string, err error) error {
	var ue *url.Error
	if err == nil || !errors.As(err, &ue) {
		return err
	}
	out := &requestFailedError{
		msg:       method + " " + path + " failed: " + requestFailureKind(err),
		timeout:   ue.Timeout(),
		temporary: ue.Temporary(),
	}
	for _, s := range failureSentinels {
		if errors.Is(ue, s) {
			out.sentinels = append(out.sentinels, s)
		}
	}
	var errno syscall.Errno
	if errors.As(ue, &errno) {
		out.errno = errno
	}
	return out
}

// rateWaitMaxExponent bounds the 429 wait doubling (far above ssi.RateLimitMaxWaitMs already).
const rateWaitMaxExponent = 20

// rateWait is how long to wait after a 429 in milliseconds (Retry-After, else 1s doubling), or
// ok=false to give up.
func rateWait(e *ssi.RateLimitError, attempt int) (waitMs int, ok bool) {
	// The exponent is capped before the shift: a negative attempt would become a huge uint (shift
	// gives 0, a hot loop) and a large one would overflow. 1000<<20 still fits a 32-bit int.
	if attempt < 0 {
		attempt = 0
	} else if attempt > rateWaitMaxExponent {
		attempt = rateWaitMaxExponent
	}
	wait := ssi.RateLimitDefaultWaitMs << uint(attempt)
	if e.RetryAfterMs != nil && *e.RetryAfterMs > 0 {
		wait = *e.RetryAfterMs
	}
	return wait, wait <= ssi.RateLimitMaxWaitMs
}

// Do sends a request: it honours the server's rate-limit headers, waits out a 429 on a GET (at
// most RateLimitMaxRetries times, never longer than RateLimitMaxWait), and retries a GET on a
// transient failure (502/503/504, connection error, timeout) up to Config.MaxGetRetries times
// with exponential backoff. A POST/PUT/DELETE/PATCH is never retried on 5xx or a connection
// error; a timeout is replayed for it only when Request.Retry forces it.
func (c *RestClient) Do(ctx context.Context, req Request) (res map[string]interface{}, err error) {
	if c.initErr != nil {
		return nil, c.initErr
	}
	req.Method = strings.ToUpper(req.Method)
	if restLog.DebugEnabled() {
		// One attempt counter for the whole call, so a replay is shown as try=2, 3...
		ctx = httplog.WithTries(ctx)
	}
	if p, ok := urlSensitivePath(req.Path); ok {
		// Applied after the retries (they read the cause); for these paths no error leaves with the URL.
		defer func() { err = withoutRequestURL(req.Method, p, err) }()
	}
	replayable := req.Method == "GET"
	if req.Retry != nil {
		replayable = *req.Retry
	}
	baseURL, err := route(c.config, req.Path)
	if err != nil {
		return nil, err
	}
	safe := isSafeMethod(req.Method)
	// One budget per logical request, shared across the 429 loop; a 429 wait is not counted in it.
	budget := newRetryBudget(safe, replayable || (safe && req.Retry == nil), c.config.MaxGetRetries,
		c.config.MaxRetries, c.config.RetryDelayMs, c.jitter)

	attempt := 0
	for {
		if err := c.rateLimiter.AcquireCtx(ctx); err != nil {
			return nil, err
		}
		result, err := c.withRetry(ctx, req, baseURL, safe, budget)
		if err == nil {
			return result, nil
		}
		var rl *ssi.RateLimitError
		if errors.As(err, &rl) {
			waitMs, ok := rateWait(rl, attempt)
			if !replayable || !ok || attempt >= ssi.RateLimitMaxRetries {
				return nil, err
			}
			restLog.Info("429 on %s: waiting %d ms (attempt %d)", req.Path, waitMs, attempt+1)
			c.rateLimiter.PauseMs(waitMs)
			attempt++
			continue
		}
		return nil, err
	}
}

// withRetry runs the request and replays it while the failure is transient and the budget allows.
// Every replay is a NEW request (headers and the current token are read again, no lock is held
// while waiting) and takes a rate-limiter token like any other call. The token is not refreshed
// here. When the budget is spent, the error of the LAST attempt is returned unchanged.
func (c *RestClient) withRetry(ctx context.Context, req Request, baseURL string, safe bool, budget *retryBudget) (map[string]interface{}, error) {
	for {
		result, err := c.once(ctx, req, baseURL)
		if err == nil {
			return result, nil
		}
		cause, ok := classifyRetry(ctx, err, safe, time.Now())
		if !ok {
			return nil, err
		}
		waitMs, ok := budget.take(cause)
		if !ok {
			return nil, err
		}
		// Log the attempt number, the status and the wait only: no URL, query, header or body.
		restLog.Info("%s retry %d/%d after %s: waiting %d ms", req.Method, budget.used, budget.maxTotal,
			describeRetryCause(cause), waitMs)
		if serr := c.sleep(ctx, time.Duration(waitMs)*time.Millisecond); serr != nil {
			return nil, serr
		}
		if aerr := c.rateLimiter.AcquireCtx(ctx); aerr != nil {
			return nil, aerr
		}
	}
}

func describeRetryCause(c retryCause) string {
	switch c.kind {
	case retryServerStatus:
		return "HTTP " + strconv.Itoa(c.status)
	case retryTimeout:
		return "timeout"
	default:
		return "connection error"
	}
}

// Request is the positional form of Do, with context.Background().
func (c *RestClient) Request(method, path string, params map[string]string, jsonBody map[string]interface{}, content []byte, headers map[string]string) (map[string]interface{}, error) {
	return c.Do(context.Background(), Request{
		Method: method, Path: path, Params: params, JSON: jsonBody, Content: content, Headers: headers,
	})
}

func (c *RestClient) Get(path string, params map[string]string, headers map[string]string) (map[string]interface{}, error) {
	return c.Request("GET", path, params, nil, nil, headers)
}

func (c *RestClient) Post(path string, jsonBody map[string]interface{}, content []byte, headers map[string]string) (map[string]interface{}, error) {
	return c.Request("POST", path, nil, jsonBody, content, headers)
}

func (c *RestClient) Put(path string, jsonBody map[string]interface{}, content []byte, headers map[string]string) (map[string]interface{}, error) {
	return c.Request("PUT", path, nil, jsonBody, content, headers)
}

func (c *RestClient) Delete(path string, jsonBody map[string]interface{}, content []byte, headers map[string]string) (map[string]interface{}, error) {
	return c.Request("DELETE", path, nil, jsonBody, content, headers)
}

func (c *RestClient) Close() {
	c.client.CloseIdleConnections()
	restLog.Info("REST client closed")
}

// Binary file download (GET data/download).
//
// The dataLink the server returns is data to be checked, not a trusted URL: it carries a one-time
// token, and the request to it carries the access token. So the link is validated before any
// byte is sent, redirects are never followed, and neither the link nor the token ever reaches a
// log line or an error.

const (
	// dataFilePath lists the files of a symbol; downloadPath is the only path a download link may
	// have. Neither the URL (query included) nor the link is ever put in an error or a log line.
	dataFilePath = "/api/v3/data/file"
	downloadPath = "/api/v3/data/download"
	// maxDownloadLinkLen bounds the link accepted from a response.
	maxDownloadLinkLen = 4096
	// downloadChunkSize is the size of one read from the body (the body is streamed, never held).
	downloadChunkSize = 256 << 10
	// downloadErrorBodyMax is how much of a 4xx/5xx body is read to find its code and msg.
	downloadErrorBodyMax = 4 << 10
)

// DownloadOptions limits one download.
type DownloadOptions struct {
	// MaxBytes is the largest body accepted (> 0).
	MaxBytes int64
	// Deadline is the most time one download may take, end to end (> 0). The caller that retries
	// a file passes a context that already carries the whole-file deadline; this value is only an
	// upper bound on top of it.
	Deadline time.Duration
}

// DownloadInterruptedError is a transfer that broke before it finished: a connection error, a
// timeout or a body cut short. The one-time link may or may not be spent, so the caller asks for a
// new link before trying again. It is an *ssi.APIError for errors.As.
type DownloadInterruptedError struct {
	ssi.APIError
}

// Unwrap lets errors.As match *ssi.APIError.
func (e *DownloadInterruptedError) Unwrap() error { return &e.APIError }

func newDownloadInterrupted(message string) *DownloadInterruptedError {
	return &DownloadInterruptedError{APIError: *ssi.NewAPIError(message, "", 0, nil)}
}

func downloadLinkRefused() error {
	return ssi.NewAPIError("the download link in the server response was refused (invalid or not a trusted host)", "", 0, nil)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7e || s[i] < 0x20 {
			return false
		}
	}
	return true
}

// isIPLiteral is true for an IPv6/IPv4 address and for anything made only of digits and dots (the
// short and number forms that some resolvers read as an address), so such a host never passes
// as a "name".
func isIPLiteral(host string) bool {
	if strings.Contains(host, ":") || net.ParseIP(host) != nil {
		return true
	}
	for i := 0; i < len(host); i++ {
		if (host[i] < '0' || host[i] > '9') && host[i] != '.' {
			return false
		}
	}
	return host != ""
}

func effectivePort(port, scheme string) string {
	if port != "" {
		return port
	}
	if scheme == "http" {
		return "80"
	}
	return "443"
}

// checkDownloadLink accepts a link only when ALL of these hold: https (http only when
// Config.APIURL is http, a local test setup); no userinfo, fragment or opaque part; the host and
// port are those of Config.APIURL (a host NAME only) or one of Config.DownloadHosts (whole-host
// comparison, ASCII only, so no prefix/suffix match and no IDN lookalike); an IP literal is
// accepted only when it is listed in DownloadHosts, never because it equals the APIURL host; the
// path is exactly /api/v3/data/download; the query is exactly one non-empty "token". The error
// never contains the link.
func checkDownloadLink(cfg *ssi.Config, link string) (*url.URL, error) {
	if link == "" || len(link) > maxDownloadLinkLen || !isASCII(link) || strings.ContainsAny(link, "#\\ ") {
		return nil, downloadLinkRefused()
	}
	u, err := url.Parse(link)
	if err != nil || u.Opaque != "" || u.User != nil || u.Fragment != "" || u.ForceQuery {
		return nil, downloadLinkRefused()
	}
	api, err := url.Parse(strings.TrimRight(cfg.APIURL, "/"))
	if err != nil || api.Hostname() == "" {
		return nil, downloadLinkRefused()
	}
	scheme, apiScheme := strings.ToLower(u.Scheme), strings.ToLower(api.Scheme)
	if scheme != "https" && !(scheme == "http" && apiScheme == "http") {
		return nil, downloadLinkRefused()
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.ContainsAny(host, "%") {
		return nil, downloadLinkRefused()
	}
	port := effectivePort(u.Port(), scheme)

	allowed := !isIPLiteral(host) && host == strings.ToLower(api.Hostname()) && port == effectivePort(api.Port(), apiScheme)
	for _, entry := range cfg.DownloadHosts {
		if allowed {
			break
		}
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" || strings.ContainsAny(entry, "/@?#\\ ") {
			continue
		}
		h, p := entry, "443"
		if sh, sp, serr := net.SplitHostPort(entry); serr == nil {
			h, p = sh, sp
		} else {
			h = strings.Trim(entry, "[]")
		}
		allowed = host == h && port == p
	}
	if !allowed {
		return nil, downloadLinkRefused()
	}

	if u.EscapedPath() != downloadPath {
		return nil, downloadLinkRefused()
	}
	vals, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(vals) != 1 || len(vals["token"]) != 1 || vals["token"][0] == "" {
		return nil, downloadLinkRefused()
	}
	return u, nil
}

// Download streams the body of a download link into dst and returns the bytes written. Only the
// access token (Authorization) is sent, and only after the link passed checkDownloadLink.
// Redirects are not followed (a 3xx is an error). Failures, none of which contains the link, the
// token or the server's headers:
//   - the link is refused, the body is empty or over MaxBytes, an unexpected status, a 3xx:
//     *ssi.APIError, not worth a retry;
//   - 401/403/429/other 4xx-5xx with the server's code and msg: the usual typed error
//     (*ssi.AuthenticationError, *ssi.ForbiddenError, *ssi.RateLimitError, *ssi.APIError);
//   - a connection error, a timeout or a body cut short: *DownloadInterruptedError;
//   - ctx cancelled: ctx.Err().
func (c *RestClient) Download(ctx context.Context, link string, opts DownloadOptions, dst io.Writer) (int64, error) {
	if c.initErr != nil {
		return 0, c.initErr
	}
	if dst == nil || opts.MaxBytes <= 0 || opts.Deadline <= 0 {
		return 0, ssi.NewValidationError("invalid download options")
	}
	target, err := checkDownloadLink(c.config, link)
	if err != nil {
		return 0, err
	}
	if err := c.rateLimiter.AcquireCtx(ctx); err != nil {
		return 0, err
	}

	// Two clocks: the end-to-end deadline, and an idle timer (time without a new byte, headers
	// included) set to Config.TimeoutMs. Either one cancels the request.
	dctx, cancelDeadline := context.WithTimeout(ctx, opts.Deadline)
	defer cancelDeadline()
	rctx, cancelIdle := context.WithCancel(dctx)
	defer cancelIdle()
	idle := time.Duration(c.config.TimeoutMs) * time.Millisecond
	if idle <= 0 {
		idle = time.Duration(ssi.DefaultTimeoutMs) * time.Millisecond
	}
	timer := time.AfterFunc(idle, cancelIdle)
	defer timer.Stop()

	httpReq, err := http.NewRequestWithContext(rctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return 0, ssi.NewValidationError("invalid request")
	}
	c.mu.Lock()
	auth, hasAuth := c.headers[HeaderAuthorization]
	ua := c.headers[HeaderUserAgent]
	c.mu.Unlock()
	httpReq.Header.Set(HeaderAccept, "*/*")
	if ua != "" {
		httpReq.Header.Set(HeaderUserAgent, ua)
	}
	if hasAuth {
		httpReq.Header.Set(HeaderAuthorization, auth)
	}

	var (
		written   int64
		dlStatus  int
		dlLength  int64
		dlFailure string
		trace     *httplog.Trace
	)
	if restLog.DebugEnabled() {
		trace = httplog.Begin(ctx, http.MethodGet, downloadPath, true)
		debugLine(trace.RequestLine("", nil, nil))
		defer func() {
			if dlFailure != "" {
				debugLine(trace.FailureLine(dlFailure))
				return
			}
			size := dlLength
			if written > 0 {
				size = written
			}
			debugLine(trace.DownloadResponseLine(dlStatus, size))
		}()
	}
	hc := &http.Client{
		Transport: c.client.Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := hc.Do(httpReq)
	if err != nil {
		// *url.Error embeds the full URL (token included): it is neither logged nor wrapped.
		dlFailure = requestFailureKind(err)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		restLog.Error("download request failed")
		if isTLSError(err) {
			return 0, ssi.NewAPIError("download connection failed: TLS verification error", "", 0, nil)
		}
		return 0, newDownloadInterrupted("download connection failed")
	}
	defer resp.Body.Close()
	timer.Reset(idle)
	dlStatus = resp.StatusCode
	if resp.ContentLength > 0 {
		dlLength = resp.ContentLength
	}

	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return 0, ssi.NewAPIError(fmt.Sprintf("download refused: unexpected redirect (HTTP %d)", resp.StatusCode),
			strconv.Itoa(resp.StatusCode), resp.StatusCode, nil)
	case resp.StatusCode >= httpStatusErrorThreshold:
		return 0, downloadErrorFor(resp)
	case resp.StatusCode != http.StatusOK:
		return 0, ssi.NewAPIError(fmt.Sprintf("unexpected download status (HTTP %d)", resp.StatusCode),
			strconv.Itoa(resp.StatusCode), resp.StatusCode, nil)
	}

	buf := make([]byte, downloadChunkSize)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			timer.Reset(idle)
			if written+int64(n) > opts.MaxBytes {
				return written, ssi.NewAPIError("downloaded file is larger than the allowed size", "", 0, nil)
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return written, ssi.NewAPIError("failed to write the downloaded file", "", 0, nil)
			}
			written += int64(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return written, ctx.Err()
			}
			return written, newDownloadInterrupted("download interrupted before the file was complete")
		}
	}
	if written == 0 {
		return 0, ssi.NewAPIError("downloaded file is empty", "", 0, nil)
	}
	return written, nil
}

// downloadErrorFor builds the error of a 4xx/5xx download answer from the server's code and msg
// only (at most downloadErrorBodyMax bytes of the body are read). The response body and headers are
// not kept on the error.
func downloadErrorFor(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, downloadErrorBodyMax))
	var body map[string]interface{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if json.Unmarshal(raw, &body) != nil {
			body = nil
		}
	}
	err := errorFor(resp, body)
	var sse *ssi.SSIError
	if errors.As(err, &sse) {
		sse.ResponseBody = nil
		sse.Headers = nil
	}
	return err
}
