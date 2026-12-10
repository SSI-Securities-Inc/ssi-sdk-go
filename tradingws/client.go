// Package tradingws is a client for the trading WebSocket (/ws/v3/trading): orders over a
// socket.
//
// It is an explicit opt-in: the Trading / Stream facades never connect to it. Open it with
// TradingWS (from an authenticated Auth) or build a Client and a Service yourself.
//
// Frame format:
//
//	{"id":"<non-empty>","method":"order.place","params":{...},"signature":"<base64 or hex>","timestamp":<epoch ms>}
//
// Rules enforced here:
//
//   - params is serialized once; that exact text is signed (RSA-SHA256, hex by default, see
//     WithSignatureEncoding) and inserted verbatim into the frame. Re-serializing it after
//     signing changes the bytes and the server answers 401013.
//   - A command whose signature the server refuses (401006/401008/401013) is never sent again,
//     in any encoding mode: the error is returned at once with the server's code.
//   - Commands that change state (orders, FCO place/cancel) need a private key; without one
//     nothing is sent (fail closed). Queries are not signed.
//   - One id can receive several frames (an immediate PD ack, later a status 200 frame with the
//     order event), so responses are delivered through a per-id channel (Call).
//   - A command that times out is never retried: it may already have been accepted. Reconcile
//     through the order.<account> event stream or query.orderBook.
//   - Only wss://. The bearer token goes in the header; params, signatures, tokens and account
//     numbers are never logged and never carried in an error.
//   - The server accepts the socket first (HTTP 101) and refuses afterwards with a
//     {"code": 401|403|429|500, "msg": ...} frame, so Connect waits a short grace period for it.
package tradingws

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/logger"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/redact"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/signature"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/transport"
)

var wsLog = logger.New("ssi_sdk.transport.trading_ws")

// SignatureEncoding is what the caller may ask for.
type SignatureEncoding string

const (
	// EncodingAuto (the default) signs as hex, what REST uses. A refused signature
	// (401006/401008/401013) is returned at once as a *ssi.TradingWSError with the server's code;
	// the command is not sent again with another encoding.
	EncodingAuto   SignatureEncoding = "auto"
	EncodingBase64 SignatureEncoding = "base64"
	EncodingHex    SignatureEncoding = "hex"
)

// mutatingMethods need a signature (matched case-insensitively).
var mutatingMethods = map[string]bool{
	"order.place": true, "order.amend": true, "order.cancel": true,
	"order.batchnew": true, "order.batchcancel": true,
	"fco.place": true, "fco.cancel": true,
}

// IsMutating reports whether the server requires a signature for method.
func IsMutating(method string) bool { return mutatingMethods[strings.ToLower(method)] }

var signatureCodes = map[string]bool{"401006": true, "401008": true, "401013": true}

// Response is a success frame: {"id","method","status":200,"result","rateLimit",...}.
type Response struct {
	ID           string
	Method       string
	Status       int
	Result       interface{}
	RateLimit    map[string]interface{}
	ReceivedTime interface{}
	// ServerProcessingTime is the server-side processing time in milliseconds (the server rounds
	// it to 2 decimals); nil when the frame has none or it is not a finite number. Like
	// ReceivedTime it is only on frames that answer a command directly, not on pushes, subscribe
	// acks or frames the server refused before the socket opened.
	ServerProcessingTime *float64
}

// ResponseFromFrame builds a response from a decoded frame; every key is optional.
func ResponseFromFrame(frame map[string]interface{}) *Response {
	r := &Response{
		ID: str(frame["id"]), Method: str(frame["method"]), Status: statusOf(frame, 200),
		Result: frame["result"], ReceivedTime: frame["receivedTime"], RateLimit: map[string]interface{}{},
		ServerProcessingTime: finiteNumber(frame["serverProcessingTime"]),
	}
	if rl, ok := frame["rateLimit"].(map[string]interface{}); ok {
		r.RateLimit = rl
	}
	return r
}

// finiteNumber reads a JSON number as a pointer; a missing key, null, string, object or a
// non-finite number is nil (never an error).
func finiteNumber(v interface{}) *float64 {
	var f float64
	switch t := v.(type) {
	case float64:
		f = t
	case float32:
		f = float64(t)
	case int:
		f = float64(t)
	case int64:
		f = float64(t)
	case json.Number:
		n, err := t.Float64()
		if err != nil {
			return nil
		}
		f = n
	default:
		return nil
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

// TradingEventKind is what a TradingEvent topic is, from its prefix.
type TradingEventKind string

const (
	// TradingEventKindOrder is a topic starting with "order." (order events).
	TradingEventKindOrder TradingEventKind = "order"
	// TradingEventKindPortfolio is a topic starting with "portfolio." (position events).
	TradingEventKindPortfolio TradingEventKind = "portfolio"
	// TradingEventKindUnknown is any other topic; never an error.
	TradingEventKindUnknown TradingEventKind = "unknown"
)

// TradingEvent is a broadcast frame of the trading socket, {"channel","topic","data"} (no "id"),
// as handed to the OnEvent handler. Data stays as decoded (it is not parsed here). The topic
// carries the account number, so neither Topic nor Data is written by String, GoString or logs.
type TradingEvent struct {
	Channel string
	Topic   string
	Data    interface{}
}

// Kind is TradingEventKindOf(Topic).
func (e TradingEvent) Kind() TradingEventKind { return TradingEventKindOf(e.Topic) }

// String prints only the kind, so %v / %+v / %s do not expose the topic (account number) or data.
func (e TradingEvent) String() string { return "TradingEvent(Kind=" + string(e.Kind()) + ")" }

// GoString does the same for %#v.
func (e TradingEvent) GoString() string { return e.String() }

// TradingEventKindOf classifies a topic by prefix ("order.", "portfolio.", case-insensitive);
// anything else, including an empty topic, is TradingEventKindUnknown.
func TradingEventKindOf(topic string) TradingEventKind {
	t := strings.ToLower(topic)
	switch {
	case strings.HasPrefix(t, "order."):
		return TradingEventKindOrder
	case strings.HasPrefix(t, "portfolio."):
		return TradingEventKindPortfolio
	}
	return TradingEventKindUnknown
}

// TradingEventFromFrame reads a frame given to the OnEvent handler as a broadcast event. It
// returns nil when the frame has no string "channel" and "topic" (for example a late command
// reply). It never panics on odd input.
func TradingEventFromFrame(frame map[string]interface{}) *TradingEvent {
	channel, okChannel := frame["channel"].(string)
	topic, okTopic := frame["topic"].(string)
	if !okChannel || !okTopic {
		return nil
	}
	return &TradingEvent{Channel: channel, Topic: topic, Data: frame["data"]}
}

func str(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	}
	return fmt.Sprint(v)
}

// statusOf reads frame["status"]: absent means def, anything unparsable (e.g. "error") means 0.
func statusOf(frame map[string]interface{}, def int) int {
	v, ok := frame["status"]
	if !ok {
		return def
	}
	switch t := v.(type) {
	case float64:
		return int(t)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n
		}
	}
	return 0
}

// marshalParams serializes params once, compactly and without HTML escaping. A json.RawMessage is
// used as is (it must already be valid JSON).
func marshalParams(params interface{}) (string, error) {
	if params == nil {
		return "{}", nil
	}
	if raw, ok := params.(json.RawMessage); ok {
		if !json.Valid(raw) {
			return "", ssi.NewValidationError("params is not valid JSON")
		}
		return string(raw), nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(params); err != nil {
		return "", ssi.NewValidationError("params cannot be encoded as JSON")
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func jsonString(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

// BuildCommand builds the text of one command frame. paramsText is inserted verbatim and, for a
// mutating method, signed as is.
func BuildCommand(method, paramsText, privateKey, requestID string, timestampMs int64, encoding string) (string, error) {
	if requestID == "" {
		return "", ssi.NewWebSocketError("a command needs a non-empty id")
	}
	if !json.Valid([]byte(paramsText)) {
		return "", ssi.NewValidationError("params is not valid JSON")
	}
	sigPart := ""
	if IsMutating(method) {
		if privateKey == "" {
			return "", ssi.NewWebSocketError("private_key is required for trading commands that change state")
		}
		sig, err := signature.SignWithEncoding(paramsText, privateKey, encoding)
		if err != nil {
			return "", err
		}
		sigPart = `,"signature":` + jsonString(sig)
	}
	return `{"id":` + jsonString(requestID) + `,"method":` + jsonString(method) + `,"params":` +
		paramsText + sigPart + `,"timestamp":` + strconv.FormatInt(timestampMs, 10) + `}`, nil
}

// Unwrap returns a success frame, or a *ssi.TradingWSError for an error frame. Error frames look
// like {"id","status": 4xx | "error","error":{"code","message"}} (fco.* answers status "error"
// with error.code "FCO_ERROR"). encodingHint ("" for none) adds a hint to signature refusals:
// "auto" (signed as hex, not resent) or the fixed encoding ("base64" / "hex").
func Unwrap(frame map[string]interface{}, encodingHint string) (map[string]interface{}, error) {
	errVal := frame["error"]
	status := statusOf(frame, 200)
	hasErr := false
	switch t := errVal.(type) {
	case nil:
	case string:
		hasErr = t != ""
	case map[string]interface{}:
		hasErr = len(t) > 0
	case bool:
		hasErr = t
	default:
		hasErr = true
	}
	if !hasErr && status < 400 {
		return frame, nil
	}
	detail, _ := errVal.(map[string]interface{})
	code, message := str(detail["code"]), str(detail["message"])
	if encodingHint == string(EncodingAuto) && signatureCodes[code] {
		message += " (signature rejected: signed as hex, the command was not resent; check that Config.PrivateKey is the key registered for this API key)"
	} else if encodingHint != "" && signatureCodes[code] {
		other := "base64"
		if encodingHint == "base64" {
			other = "hex"
		}
		message += fmt.Sprintf(" (signature rejected: signed as %s; if every signed command fails this way pass WithSignatureEncoding(%q) to the trading WS client)", encodingHint, other)
	}
	return nil, ssi.NewTradingWSError(status, code, message)
}

// IsRejection reports a post-upgrade refusal: {"code": 401|403|429|500, "msg": ...} with no id.
func IsRejection(frame map[string]interface{}) bool {
	_, hasID := frame["id"]
	_, hasCode := frame["code"]
	_, hasMsg := frame["msg"]
	_, hasMessage := frame["message"]
	return !hasID && hasCode && (hasMsg || hasMessage)
}

// RejectionError is the error for a refusal frame (401 token, 403 missing tradingws:*:*, 429).
func RejectionError(frame map[string]interface{}) *ssi.TradingWSError {
	status := 0
	switch t := frame["code"].(type) {
	case float64:
		status = int(t)
	case string:
		status, _ = strconv.Atoi(strings.TrimSpace(t))
	}
	message := str(frame["msg"])
	if message == "" {
		message = str(frame["message"])
	}
	return ssi.NewTradingWSError(status, str(frame["code"]), message)
}

func decodeFrame(raw []byte) map[string]interface{} {
	var frame map[string]interface{}
	if err := json.Unmarshal(raw, &frame); err != nil || frame == nil {
		wsLog.Error("Dropped a non-JSON trading frame (%d bytes)", len(raw))
		return nil
	}
	return frame
}

// ── options ──────────────────────────────────────────────────────────────────

type conn interface {
	WriteMessage(messageType int, data []byte) error
	ReadMessage() (int, []byte, error)
	Close() error
}

type dialFunc func(ctx context.Context, url string, header http.Header, timeout time.Duration) (conn, error)

type options struct {
	encoding         SignatureEncoding
	timeout          time.Duration
	userAgent        string
	handshakeGrace   time.Duration
	respectRateLimit bool
	maxRateLimitWait time.Duration
	pingInterval     time.Duration
	dial             dialFunc
	now              func() time.Time
	sleep            func(ctx context.Context, d time.Duration) error
}

// Option tunes the client.
type Option func(*options)

// WithSignatureEncoding fixes the encoding ("base64" / "hex") or leaves it on "auto" (default).
func WithSignatureEncoding(e SignatureEncoding) Option { return func(o *options) { o.encoding = e } }

// WithRequestTimeoutMs is how long to wait for a response before giving up (no retry), in
// milliseconds. Default 10000.
func WithRequestTimeoutMs(ms int) Option {
	return func(o *options) { o.timeout = time.Duration(ms) * time.Millisecond }
}

// WithUserAgent sets the User-Agent of the upgrade request (default: the SDK's browser-like one;
// the gateway's firewall answers 403 to a bare library one).
func WithUserAgent(ua string) Option { return func(o *options) { o.userAgent = ua } }

// WithHandshakeGrace is how long Connect waits after the upgrade for the refusal frame the server
// sends after HTTP 101, in milliseconds. 0 skips. Default 500.
func WithHandshakeGraceMs(ms int) Option {
	return func(o *options) { o.handshakeGrace = time.Duration(ms) * time.Millisecond }
}

// WithRespectRateLimit makes the client wait for a response's resetMs (at most
// WithMaxRateLimitWaitMs) once remaining hits 0, instead of getting a 429. Default true.
func WithRespectRateLimit(on bool) Option { return func(o *options) { o.respectRateLimit = on } }

// WithMaxRateLimitWaitMs bounds that wait, in milliseconds. Default 2000.
func WithMaxRateLimitWaitMs(ms int) Option {
	return func(o *options) { o.maxRateLimitWait = time.Duration(ms) * time.Millisecond }
}

// WithPingIntervalMs sends ping_pong this often (milliseconds) to notice a hung connection
// early. 0 disables. Default 30000.
func WithPingIntervalMs(ms int) Option {
	return func(o *options) { o.pingInterval = time.Duration(ms) * time.Millisecond }
}

func defaultOptions() options {
	return options{
		encoding: EncodingAuto, timeout: 10 * time.Second, handshakeGrace: 500 * time.Millisecond,
		respectRateLimit: true, maxRateLimitWait: 2 * time.Second, pingInterval: 30 * time.Second,
		dial: realDial, now: time.Now, sleep: realSleep,
	}
}

func realSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func realDial(ctx context.Context, rawURL string, header http.Header, timeout time.Duration) (conn, error) {
	d := &websocket.Dialer{HandshakeTimeout: timeout, Proxy: http.ProxyFromEnvironment}
	c, resp, err := d.DialContext(ctx, rawURL, header)
	if err != nil {
		if resp != nil {
			return nil, fmt.Errorf("handshake refused with HTTP %d", resp.StatusCode)
		}
		return nil, errors.New("could not open the socket")
	}
	return c, nil
}

// ── client ───────────────────────────────────────────────────────────────────

type item struct {
	frame  map[string]interface{}
	err    error
	closed bool
	// closeInfo is how the server closed the socket (only with closed; nil when this client did).
	closeInfo *transport.CloseInfo
}

// maxResetMs bounds the resetMs the server reports before it is converted to a Duration: a huge
// (or infinite) value would overflow the conversion, turn negative and stop the client from
// waiting at all. The wait is further bounded by WithMaxRateLimitWaitMs (2000 by default).
const maxResetMs = float64(time.Hour / time.Millisecond)

// resetWait is the wait the server's resetMs asks for, clamped to [0, one hour] before the
// multiplication (not a number and negative values mean no wait).
func resetWait(resetMs float64) time.Duration {
	if !(resetMs > 0) { // also NaN
		return 0
	}
	if resetMs > maxResetMs {
		resetMs = maxResetMs
	}
	return time.Duration(resetMs * float64(time.Millisecond))
}

// Client is the low-level trading WebSocket client. It is safe for concurrent use.
type Client struct {
	url           string
	tokenProvider func() (string, error)
	privateKey    string
	o             options

	mu           sync.Mutex
	sendMu       sync.Mutex
	conn         conn
	done         chan struct{}
	stop         chan struct{}
	pending      map[string]chan item
	encoding     string // "base64" or "hex": what signatures use (auto is hex); never changes
	rejection    *ssi.TradingWSError
	blockedUntil time.Time
	rateLimit    map[string]interface{}
	onEvent      func(map[string]interface{})
	onClose      func(transport.CloseInfo)
	lastClose    *transport.CloseInfo

	// ackSem runs SubscribeWithAck calls one at a time (a buffered channel of 1, so waiting for
	// it respects the context); created on first use. ackWaiter is the one call waiting for its
	// ack, if any. Both are guarded by mu.
	ackSem    chan struct{}
	ackWaiter *ackWaiter
}

// NewClient creates the client; rawURL must be wss://<domain>/ws/v3/trading
// (Config.TradingWSURL()). tokenProvider is called on every Connect. privateKey signs
// state-changing commands (Config.PrivateKey).
func NewClient(rawURL string, tokenProvider func() (string, error), privateKey string, opts ...Option) (*Client, error) {
	if err := requireWSS(rawURL); err != nil {
		return nil, err
	}
	o := defaultOptions()
	for _, fn := range opts {
		fn(&o)
	}
	switch o.encoding {
	case EncodingAuto, EncodingBase64, EncodingHex:
	default:
		return nil, ssi.NewValidationError(fmt.Sprintf("signature encoding must be auto, base64 or hex, got %q", o.encoding))
	}
	if o.timeout <= 0 {
		o.timeout = 10 * time.Second
	}
	if o.userAgent == "" {
		o.userAgent = ssi.DefaultUserAgent
	}
	enc := string(o.encoding)
	if o.encoding == EncodingAuto {
		enc = string(EncodingHex)
	}
	return &Client{
		url: rawURL, tokenProvider: tokenProvider, privateKey: privateKey, o: o,
		pending: map[string]chan item{}, encoding: enc, rateLimit: map[string]interface{}{},
	}, nil
}

// requireWSS refuses a socket that is not TLS-protected: the bearer token travels in it.
func requireWSS(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || strings.ToLower(u.Scheme) != "wss" {
		return ssi.NewWebSocketError(fmt.Sprintf("trading WebSocket URL must use wss://, got %q", redact.SafeURL(rawURL)))
	}
	return nil
}

// SetOnEvent sets the handler for frames that carry no command id (subscription acks, order and
// portfolio events). Pass nil to clear it. A panic in the handler is recovered and logged.
func (c *Client) SetOnEvent(fn func(map[string]interface{})) {
	c.mu.Lock()
	c.onEvent = fn
	c.mu.Unlock()
}

// SetOnClose sets the callback that receives the close code and reason each time the server ends
// the socket or the connection drops (code 1006 when there was no close frame); nil clears it. It
// is called once per closed socket and NOT when this client closes the socket itself (Close,
// Connect replacing a stale socket). It runs on the reader goroutine with no lock held, after
// waiting commands were woken: keep it short. A panic in it is recovered. The reason is text from
// the server for people and logs, not a contract.
func (c *Client) SetOnClose(fn func(transport.CloseInfo)) {
	c.mu.Lock()
	c.onClose = fn
	c.mu.Unlock()
}

// LastCloseInfo is how the latest socket was closed by the server (or dropped); nil before the
// first such close and after a new Connect.
func (c *Client) LastCloseInfo() *transport.CloseInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastClose == nil {
		return nil
	}
	info := *c.lastClose
	return &info
}

// IsConnected reports whether the socket is open and the reader is running.
func (c *Client) IsConnected() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectedLocked()
}

func (c *Client) connectedLocked() bool {
	if c.conn == nil || c.done == nil {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Rejection is the refusal the server sent after the upgrade (401/403/429/500), if any.
func (c *Client) Rejection() *ssi.TradingWSError {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rejection
}

// RateLimit is a copy of the latest quota the server reported ("remaining", "resetMs", ...).
func (c *Client) RateLimit() map[string]interface{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]interface{}, len(c.rateLimit))
	for k, v := range c.rateLimit {
		out[k] = v
	}
	return out
}

// Connect opens the socket with the bearer token in the header and waits the handshake grace for a
// post-upgrade refusal.
func (c *Client) Connect(ctx context.Context) error {
	c.mu.Lock()
	if c.connectedLocked() {
		c.mu.Unlock()
		return nil
	}
	stale := c.conn
	c.conn = nil
	c.mu.Unlock()
	if stale != nil {
		_ = stale.Close()
	}

	token, err := c.tokenProvider()
	if err != nil {
		return err
	}
	header := http.Header{}
	header.Set(ssi.HeaderAuthorization, ssi.AuthSchemeBearer+token)
	header.Set(ssi.HeaderUserAgent, c.o.userAgent)
	nc, err := c.o.dial(ctx, c.url, header, c.o.timeout)
	if err != nil {
		return ssi.NewWebSocketError("failed to connect to the trading WebSocket: " + err.Error())
	}

	done := make(chan struct{})
	stop := make(chan struct{})
	c.mu.Lock()
	c.conn, c.done, c.stop, c.rejection, c.lastClose = nc, done, stop, nil, nil
	c.mu.Unlock()
	go c.readLoop(nc, done)

	var waited time.Duration
	const step = 50 * time.Millisecond
	for waited < c.o.handshakeGrace {
		if rej := c.Rejection(); rej != nil {
			break
		}
		select {
		case <-done:
			waited = c.o.handshakeGrace
			continue
		default:
		}
		if err := c.o.sleep(ctx, step); err != nil {
			c.Close()
			return err
		}
		waited += step
	}
	if rej := c.Rejection(); rej != nil {
		c.Close()
		return rej
	}
	if c.o.pingInterval > 0 {
		go c.pingLoop(stop)
	}
	return nil
}

func (c *Client) pingLoop(stop <-chan struct{}) {
	t := time.NewTicker(c.o.pingInterval)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if err := c.Ping(); err != nil {
				return
			}
		}
	}
}

// Close closes the socket, stops the reader and wakes every waiter. It is safe to call twice.
func (c *Client) Close() {
	c.mu.Lock()
	nc, done, stop := c.conn, c.done, c.stop
	c.conn, c.stop = nil, nil
	c.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if nc != nil {
		_ = nc.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}
	c.failPending(nil)
}

// failPending wakes every waiter: with err when the server refused the connection, or as closed.
func (c *Client) failPending(err *ssi.TradingWSError) { c.failPendingWith(err, nil) }

// failPendingWith is failPending; info (when err is nil) is how the server closed the socket, and
// goes into the error of each waiting command.
func (c *Client) failPendingWith(err *ssi.TradingWSError, info *transport.CloseInfo) {
	c.mu.Lock()
	waiting := c.pending
	c.pending = map[string]chan item{}
	aw := c.ackWaiter
	c.mu.Unlock()
	if aw != nil { // the call waiting for a subscribe ack is woken too
		out := ackOutcome{closed: true, closeInfo: info}
		if err != nil {
			out = ackOutcome{err: sanitizeRejection(err)}
		}
		aw.deliver(out)
	}
	for _, ch := range waiting {
		it := item{closed: true, closeInfo: info}
		if err != nil {
			it = item{err: err}
		}
		select {
		case ch <- it:
		default:
		}
	}
}

// serverClosed decides whether the read error on nc is the server ending the socket (true) or
// this client closing it (Close and Connect detach the socket from the client first). When it is
// the server, the close code and reason are kept for LastCloseInfo.
func (c *Client) serverClosed(nc conn, err error) *transport.CloseInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nc {
		return nil
	}
	info := transport.CloseInfoFromError(err)
	c.lastClose = &info
	return &info
}

// noteClosed logs the close and calls the OnClose callback (no lock held; a panic is recovered).
func (c *Client) noteClosed(info transport.CloseInfo) {
	c.mu.Lock()
	handler := c.onClose
	c.mu.Unlock()
	switch {
	case info.Code == 0 && info.Reason == "":
	case info.IsNormal():
		wsLog.Info("Trading WebSocket closed by the server (%s)", info)
	default:
		wsLog.Warn("Trading WebSocket closed by the server (%s)", info)
	}
	if handler == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			wsLog.Debug("Error in the OnClose handler: %T", r) // type only: never the content
		}
	}()
	handler(info)
}

func (c *Client) readLoop(nc conn, done chan struct{}) {
	var closed *transport.CloseInfo
	defer func() {
		// wake the waiting commands first so a slow or failing callback cannot leave them hanging
		c.failPendingWith(nil, closed)
		close(done)
		if closed != nil {
			c.noteClosed(*closed)
		}
	}()
	for {
		_, raw, err := nc.ReadMessage()
		if err != nil {
			closed = c.serverClosed(nc, err)
			return
		}
		frame := decodeFrame(raw)
		if frame == nil {
			continue
		}
		if IsRejection(frame) {
			rej := RejectionError(frame)
			c.mu.Lock()
			c.rejection = rej
			c.mu.Unlock()
			c.failPending(rej)
			continue
		}
		var ch chan item
		var handler func(map[string]interface{})
		c.mu.Lock()
		if id, ok := frame["id"].(string); ok {
			ch = c.pending[id]
		}
		handler = c.onEvent
		aw := c.ackWaiter
		c.mu.Unlock()
		if aw != nil && c.takeAck(frame, aw) {
			continue
		}
		if ch != nil {
			select {
			case ch <- item{frame: frame}:
			default:
				wsLog.Error("Dropped a trading response frame: the per-command buffer is full")
			}
		} else if handler != nil {
			func() {
				defer func() {
					if r := recover(); r != nil {
						wsLog.Error("Error in the OnEvent handler: %s", redact.MaskBearer(fmt.Sprint(r)))
					}
				}()
				handler(frame)
			}()
		}
	}
}

func (c *Client) newID() (string, error) {
	for {
		b := make([]byte, 8)
		if _, err := rand.Read(b); err != nil {
			return "", ssi.NewWebSocketError("could not generate a command id")
		}
		id := hex.EncodeToString(b)
		c.mu.Lock()
		_, used := c.pending[id]
		c.mu.Unlock()
		if !used {
			return id, nil
		}
	}
}

// Call is one in-flight command: every frame the server sends with its id arrives through Next.
type Call struct {
	c  *Client
	id string
	ch chan item
}

// Close stops routing frames to the call; later frames with that id go to the OnEvent handler.
func (k *Call) Close() {
	k.c.mu.Lock()
	if k.c.pending[k.id] == k.ch {
		delete(k.c.pending, k.id)
	}
	k.c.mu.Unlock()
}

// Next takes the next frame of the call. timeoutMs (milliseconds) <= 0 uses the client's request
// timeout.
//
// Errors: *ssi.TradingWSError for an error frame or a refusal; *ssi.WebSocketError on timeout (the
// command is NOT retried) or a closed connection.
func (k *Call) Next(ctx context.Context, timeoutMs int) (*Response, error) {
	return k.c.next(ctx, k, time.Duration(timeoutMs)*time.Millisecond, k.c.hint())
}

// hint is the signature-refusal hint for Unwrap: "auto", "base64" or "hex".
func (c *Client) hint() string { return string(c.o.encoding) }

func (c *Client) next(ctx context.Context, k *Call, timeout time.Duration, hint string) (*Response, error) {
	if timeout <= 0 {
		timeout = c.o.timeout
	}
	t := time.NewTimer(timeout)
	defer t.Stop()
	select {
	case it := <-k.ch:
		if it.err != nil {
			return nil, it.err
		}
		if it.closed {
			message := "connection closed before the response arrived"
			if it.closeInfo != nil {
				message += " (" + it.closeInfo.String() + ")"
			}
			return nil, ssi.NewWebSocketError(message)
		}
		frame, err := Unwrap(it.frame, hint)
		if err != nil {
			return nil, err
		}
		resp := ResponseFromFrame(frame)
		c.noteRateLimit(resp.RateLimit)
		return resp, nil
	case <-t.C:
		return nil, ssi.NewWebSocketError("timed out waiting for a response (not retried)")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Client) noteRateLimit(rl map[string]interface{}) {
	if len(rl) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rateLimit = rl
	if rem, ok := rl["remaining"].(float64); ok && rem == 0 {
		reset, _ := rl["resetMs"].(float64)
		wait := resetWait(reset)
		if wait > c.o.maxRateLimitWait {
			wait = c.o.maxRateLimitWait
		}
		c.blockedUntil = c.o.now().Add(wait)
	}
}

// RequestStream sends one command and returns its Call; the caller releases it with Call.Close.
// params is serialized once (pass a json.RawMessage for text you already serialized).
func (c *Client) RequestStream(ctx context.Context, method string, params interface{}) (*Call, error) {
	text, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	enc := c.encoding
	c.mu.Unlock()
	return c.send(ctx, method, text, enc)
}

func (c *Client) send(ctx context.Context, method, paramsText, enc string) (*Call, error) {
	c.mu.Lock()
	rej, nc, blocked := c.rejection, c.conn, c.blockedUntil
	c.mu.Unlock()
	if rej != nil {
		return nil, rej
	}
	if nc == nil {
		return nil, ssi.NewWebSocketError("not connected")
	}
	if c.o.respectRateLimit {
		if wait := blocked.Sub(c.o.now()); wait > 0 {
			if err := c.o.sleep(ctx, wait); err != nil {
				return nil, err
			}
		}
	}
	id, err := c.newID()
	if err != nil {
		return nil, err
	}
	raw, err := BuildCommand(method, paramsText, c.privateKey, id, c.o.now().UnixMilli(), enc)
	if err != nil {
		return nil, err
	}
	ch := make(chan item, 16)
	c.mu.Lock()
	c.pending[id] = ch
	c.mu.Unlock()
	call := &Call{c: c, id: id, ch: ch}
	c.sendMu.Lock()
	err = nc.WriteMessage(websocket.TextMessage, []byte(raw))
	c.sendMu.Unlock()
	if err != nil {
		call.Close()
		return nil, ssi.NewWebSocketError(fmt.Sprintf("failed to send %s: %T", method, err))
	}
	return call, nil
}

// Request sends one command and returns its first response frame (the ack). It is never
// retried or re-sent, whatever the encoding mode: a command whose signature the server refused
// (401006/401008/401013, it was NOT executed) returns that *ssi.TradingWSError at once.
//
// For order.* the ack carries orderStatus "PD"; the final result arrives later on the
// order.<account> events. Use RequestStream to also see the second frame with the same id.
func (c *Client) Request(ctx context.Context, method string, params interface{}) (*Response, error) {
	text, err := marshalParams(params)
	if err != nil {
		return nil, err
	}
	return c.request(ctx, method, text)
}

func (c *Client) request(ctx context.Context, method, text string) (*Response, error) {
	c.mu.Lock()
	enc := c.encoding
	c.mu.Unlock()
	call, err := c.send(ctx, method, text, enc)
	if err != nil {
		return nil, err
	}
	defer call.Close()
	return c.next(ctx, call, 0, c.hint())
}

type subscriptionFrame struct {
	Method  string   `json:"method"`
	Channel string   `json:"channel"`
	Topics  []string `json:"topics"`
}

// Subscribe sends a subscription frame (no id, so the server treats it as a subscription). The ack
// and the later events carry no command id, so they arrive on the OnEvent handler.
func (c *Client) Subscribe(channel string, topics []string) error {
	return c.sendSubscription("SUBSCRIBE", channel, topics)
}

// maxAckTimeoutMs bounds WithAckTimeoutMs (it keeps the Duration conversion far from overflow).
const maxAckTimeoutMs = math.MaxInt32

type ackOptions struct {
	timeoutMs int
	set       bool
}

// AckOption tunes one SubscribeWithAck call.
type AckOption func(*ackOptions)

// WithAckTimeoutMs is how long one SubscribeWithAck call waits for its ack, in milliseconds,
// counted from the moment the frame is sent (time spent queued behind an earlier call does not
// count). It must be > 0 (and at most 2147483647), else the call returns a *ssi.ValidationError
// before anything is sent. Default: the client's request timeout (WithRequestTimeoutMs, 10000).
func WithAckTimeoutMs(ms int) AckOption {
	return func(o *ackOptions) { o.timeoutMs, o.set = ms, true }
}

// ackOutcome is what wakes the call waiting for its ack: the ack, an error (the server refused the
// connection), or a closed socket (with the close code and reason when the server closed it).
type ackOutcome struct {
	result    *SubscribeAckResult
	err       error
	closed    bool
	closeInfo *transport.CloseInfo
}

// ackWaiter is the single call waiting for the ack of its SUBSCRIBE (see Client.ackWaiter).
type ackWaiter struct {
	method, channel string
	ch              chan ackOutcome // buffered 1: the reader never blocks on it
}

// deliver hands the waiter its outcome; false when it already has one (the frame is then not taken).
func (w *ackWaiter) deliver(out ackOutcome) bool {
	select {
	case w.ch <- out:
		return true
	default:
		return false
	}
}

// sanitizeRejection is a refusal error with the server text cleaned and cut like an ack message
// (control characters removed, at most 200 characters), for the error a subscribe call returns.
func sanitizeRejection(e *ssi.TradingWSError) *ssi.TradingWSError {
	return ssi.NewTradingWSError(e.Status, cleanAckText(e.ErrorCode, maxAckStatusChars),
		cleanAckText(e.ServerMessage, maxAckMessageChars))
}

func closedAckError(info *transport.CloseInfo) error {
	message := "connection closed before the subscribe ack arrived"
	if info != nil {
		message += " (" + info.String() + ")"
	}
	return ssi.NewWebSocketError(message)
}

// ackSemaphore is the lock that runs SubscribeWithAck calls one at a time.
func (c *Client) ackSemaphore() chan struct{} {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ackSem == nil {
		c.ackSem = make(chan struct{}, 1)
	}
	return c.ackSem
}

// takeAck gives frame to the waiting call when it is that call's ack: no "id", and "method" and
// "channel" equal to what the call sent (ignoring ASCII case, as the server does). Any other frame
// (another channel or method, a command reply, an event) is not taken and goes on to OnEvent.
func (c *Client) takeAck(frame map[string]interface{}, w *ackWaiter) bool {
	if _, hasID := frame["id"]; hasID {
		return false
	}
	method, okMethod := frame["method"].(string)
	channel, okChannel := frame["channel"].(string)
	if !okMethod || !okChannel || !asciiEqualFold(method, w.method) || !asciiEqualFold(channel, w.channel) {
		return false
	}
	res := ackFromFrame(frame)
	// categories and counts only: topic names carry account numbers and are never logged
	if len(res.Rejected) > 0 {
		parts := make([]string, 0, len(res.Rejected))
		for _, r := range res.Rejected {
			count := "?"
			if r.Count != AckCountUnknown {
				count = strconv.Itoa(r.Count)
			}
			parts = append(parts, r.Category+" x"+count)
		}
		wsLog.Warn("Trading WebSocket subscribe was refused in part (%s)", strings.Join(parts, ", "))
	}
	if res.Unparsed {
		// the dropped text may hold topic names: say only that something was not understood
		wsLog.Warn("Trading WebSocket subscribe ack had text the SDK did not recognise (dropped)")
	}
	return w.deliver(ackOutcome{result: res})
}

// SubscribeWithAck sends a SUBSCRIBE and WAITS for the server's ack. Subscribe, which does not
// wait, is unchanged.
//
// The ack is a frame without "id" whose "method" and "channel" match the ones sent (ignoring
// ASCII case); it is consumed here and not handed to OnEvent. Frames that do not match (another
// channel or method, a frame with an id) go to OnEvent as before.
//
// Results and errors:
//
//   - Status "ok": the *SubscribeAckResult. A partial refusal is Status "ok" with Partial true and
//     the categories in Rejected.
//   - Status "error" (every topic refused, wrong channel...): a *ssi.TradingWSError with ErrorCode
//     "SUBSCRIBE_ERROR" and Status 0; its text is built by the SDK, never the server text (a fixed
//     text when nothing was recognised).
//   - Status that is not "ok" / "error" (after trim, ignoring ASCII case; missing, not a string,
//     too long, "denied"...): NOT taken as subscribed: a *ssi.TradingWSError with ErrorCode
//     "SUBSCRIBE_ERROR" and the fixed text "subscribe ack had an unrecognised status"; the value
//     is never echoed.
//   - No ack within the timeout (WithAckTimeoutMs, default the request timeout): a plain
//     *ssi.WebSocketError (not a TradingWSError), "timed out waiting for the subscribe ack (not
//     retried)".
//   - The socket closing (the server, or Close) while waiting: a *ssi.WebSocketError with the
//     close code and reason when the server closed it. A refusal frame ({"code","msg"}) while
//     waiting: the *ssi.TradingWSError of the refusal, with its text cleaned and cut to 200
//     characters.
//   - ctx canceled or expired, while waiting for the ack or for an earlier call: ctx.Err().
//   - Bad input (empty channel, no topics or an empty topic, a timeout out of range): a
//     *ssi.ValidationError; nothing is sent.
//
// Message, Rejected and Subscribed come from the TEXT of the ack, so they depend on the server's
// wording. The server writes the names of the refused topics (account numbers) into that text for
// Invalid, Denied (scope) and Denied (account); only Rejected (subscription limit reached) has a
// plain count. The SDK counts the names and drops them: no result, error or log holds a topic
// name, and Message is built by the SDK from the parts it recognised. Text it does not recognise is
// dropped and Unparsed is set; then treat the result as incomplete and check the subscription by
// other means.
//
// KNOWN LIMIT: the ack has no id, so it is matched only by method and channel. Calls on one client
// run one at a time, in order (a later call waits for the earlier one, honouring its own ctx), and
// a failure of one never blocks the next. But an ack that arrives AFTER a timeout can be taken as
// the ack of the NEXT call on the same channel. After a timeout, wait and re-check the
// subscription before subscribing that channel again. A plain Subscribe has the same wire form and
// is not part of the queue: do not run it on the same channel at the same time.
//
// It is never retried. A subscribe is not an order, but a repeat would double the ack.
func (c *Client) SubscribeWithAck(ctx context.Context, channel string, topics []string, opts ...AckOption) (*SubscribeAckResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(channel) == "" {
		return nil, ssi.NewValidationError("channel must be a non-empty string")
	}
	if len(topics) == 0 {
		return nil, ssi.NewValidationError("topics must be a non-empty list of non-empty strings")
	}
	for _, t := range topics {
		if t == "" {
			return nil, ssi.NewValidationError("topics must be a non-empty list of non-empty strings")
		}
	}
	var ao ackOptions
	for _, fn := range opts {
		if fn != nil {
			fn(&ao)
		}
	}
	timeout := c.o.timeout
	if ao.set {
		if ao.timeoutMs <= 0 || ao.timeoutMs > maxAckTimeoutMs {
			return nil, ssi.NewValidationError("timeout must be greater than 0 milliseconds")
		}
		timeout = time.Duration(ao.timeoutMs) * time.Millisecond
	}
	list := append([]string(nil), topics...)

	// one call at a time; waiting for the turn respects ctx
	sem := c.ackSemaphore()
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-sem }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.mu.Lock()
	rej, connected, done := c.rejection, c.connectedLocked(), c.done
	c.mu.Unlock()
	if rej != nil {
		return nil, sanitizeRejection(rej)
	}
	if !connected {
		return nil, ssi.NewWebSocketError("not connected")
	}

	w := &ackWaiter{method: "SUBSCRIBE", channel: channel, ch: make(chan ackOutcome, 1)}
	c.mu.Lock()
	c.ackWaiter = w // before the send: the ack may come back at once
	c.mu.Unlock()
	defer func() { // every way out clears the waiter
		c.mu.Lock()
		if c.ackWaiter == w {
			c.ackWaiter = nil
		}
		c.mu.Unlock()
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	if err := c.sendSubscription("SUBSCRIBE", channel, list); err != nil {
		return nil, err
	}
	select {
	case out := <-w.ch:
		return ackOutcomeResult(out)
	case <-done:
		select { // the reader may have handed over an outcome just before it closed done
		case out := <-w.ch:
			return ackOutcomeResult(out)
		default:
		}
		return nil, closedAckError(c.LastCloseInfo())
	case <-timer.C:
		wsLog.Warn("Trading WebSocket subscribe ack timed out (not retried)")
		return nil, ssi.NewWebSocketError("timed out waiting for the subscribe ack (not retried)")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ackOutcomeResult maps what woke the call to its return values. Only Status "ok" is a success.
func ackOutcomeResult(out ackOutcome) (*SubscribeAckResult, error) {
	switch {
	case out.err != nil:
		return nil, out.err
	case out.closed:
		return nil, closedAckError(out.closeInfo)
	case out.result == nil:
		return nil, ssi.NewTradingWSError(0, subscribeErrorCode, unknownStatusText)
	}
	switch out.result.Status {
	case statusOK:
		return out.result, nil
	case statusError:
		message := out.result.Message // built by the SDK, never server text
		if message == "" {
			message = refusedText
		}
		return nil, ssi.NewTradingWSError(0, subscribeErrorCode, message)
	}
	return nil, ssi.NewTradingWSError(0, subscribeErrorCode, unknownStatusText)
}

// Unsubscribe removes topics subscribed with Subscribe; no topics drops every one on the channel.
func (c *Client) Unsubscribe(channel string, topics []string) error {
	return c.sendSubscription("UNSUBSCRIBE", channel, topics)
}

// Ping sends PING_PONG; the ack arrives on the OnEvent handler.
func (c *Client) Ping() error {
	return c.sendFrame([]byte(`{"method":"PING_PONG"}`))
}

func (c *Client) sendSubscription(method, channel string, topics []string) error {
	if topics == nil {
		topics = []string{}
	}
	b, err := json.Marshal(subscriptionFrame{Method: method, Channel: channel, Topics: topics})
	if err != nil {
		return ssi.NewValidationError("topics cannot be encoded as JSON")
	}
	return c.sendFrame(b)
}

func (c *Client) sendFrame(b []byte) error {
	c.mu.Lock()
	nc := c.conn
	c.mu.Unlock()
	if nc == nil {
		return ssi.NewWebSocketError("not connected")
	}
	c.sendMu.Lock()
	err := nc.WriteMessage(websocket.TextMessage, b)
	c.sendMu.Unlock()
	if err != nil {
		return ssi.NewWebSocketError(fmt.Sprintf("failed to send: %T", err))
	}
	return nil
}
