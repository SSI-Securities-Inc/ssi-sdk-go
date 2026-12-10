# AGENT.md - Integration Guide for AI Coding Assistants: ssi-sdk-go 3.4.2

This guide is for AI coding assistants and for people who write code against `ssi-sdk-go` 3.4.2 (module `github.com/SSI-Securities-Inc/ssi-sdk-go/v3`). It is meant to be complete enough that you never have to guess a name, a default or a behaviour. Every name in backticks exists in the SDK source of this repository, except standard Go names (for example `context.Context`, `errors.As`, `*url.Error`, `net/http`), `go` commands, file names, the import alias `fc`, variable names inside examples (`svc`, `urlErr`, `r`), placeholders (`YOUR_*`) and name patterns (`XxxFromMap`, `...Ms`, `...WithAck`, `...WithOptions`).

Source of truth: the Go code in this folder (`go doc -all ./<package>` prints every exported name). If this guide and the code ever disagree, the code wins. Statements about the server come from the SDK code and its comments; nothing here was checked against the live server. Related files: `API_METHODS.md` (method list), `README.md` (usage guide, Vietnamese), `CHANGELOG.md` (history and breaking changes).

Contents:
1. Installation, version, runtime
2. Configuration
3. Authentication
4. Public API reference (every exported function and method)
5. Models and fields
6. Enums, constants, error codes
7. Streaming and Trading WebSocket behaviour
8. Safety rules for generated integration code
9. Code examples
10. Upgrading from 3.3.2, and known limitations

---

## 1. Installation, version, runtime

```bash
go get github.com/SSI-Securities-Inc/ssi-sdk-go/v3@v3.4.2
```

| Item | Value |
|------|-------|
| Module path | `github.com/SSI-Securities-Inc/ssi-sdk-go/v3` (the `/v3` suffix is part of every import path) |
| Version | 3.4.2 (`ssisdk.Version` = `"3.4.2"`, file `version.go`) |
| Go | 1.22 or later (`go 1.22` in `go.mod`) |
| External dependencies | `github.com/gorilla/websocket` v1.5.3 only |
| Root package | `ssisdk` at the module root: `Config`, error types, constants, validators. Import it with an alias, for example `fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"` (this guide uses `fc`). |
| Facade package | `ssi` (`.../v3/ssi`): `NewConfig`, `NewAuth`, `NewData`, `NewTrading`, `NewStream`. `ssi.Config` is an alias of `fc.Config`. |
| Service packages | `market`, `account`, `portfolio`, `trading`, `stream`, `tradingws`, `auth`, `transport` |
| Not importable | `internal/...` (`internal/util`, `internal/signature`, `internal/redact`, `internal/device`, `internal/ratelimit`, `internal/logger`). Go forbids importing them from outside this module: helpers such as `util.BeginningOfDay()` / `EndOfDay()` are not available to you, format dates yourself (layouts `fc.DateLayout` = `"2006/01/02"`, `fc.DateTimeLayout` = `"2006/01/02 15:04:05"`). |
| Error model | Every call returns `error` last; no panics for bad input. Use `errors.As` with the types in 6.2. Never compare error strings. |
| Optional server values | Pointers (`*int`, `*float64`, `*string`): `nil` means the server did not send it. Do not replace `nil` with 0. |
| Durations | Always `int` milliseconds with an `Ms` suffix (`TimeoutMs`, `RetryDelayMs`, `RetryAfterMs`, `timeoutMs`, `WithRequestTimeoutMs`, `Wait(*int)`, ...). |
| Money and prices | `float64` (approximate). Data REST models also carry exact `...Raw` strings (see 5.2 and 8). |
| Context | REST services take no `context.Context`; their bound is `Config.TimeoutMs` plus the GET retry budget. `tradingws` methods, `Auth.EnsureAuthenticatedWith` and `transport.RestClient.Do` take a `context.Context`. |

Check that the SDK builds:

```bash
gofmt -l .
go build ./...
go vet ./...
```

---

## 2. Configuration

### 2.1 `Config` (root package, alias `ssi.Config`)

Create it with `ssi.NewConfig(clientID)` (or `fc.NewConfig`) and then set fields **by name**. Do not build `Config` as a struct literal:

- A struct literal leaves every field you do not name at its Go zero value, and several zero values mean "off" or "unlimited" (table below), not "default".
- A positional (unkeyed) literal no longer compiles in 3.4.2 and cannot be fixed by appending values: `MaxGetRetries` sits between `MaxRetries` and `RetryDelayMs`, and `AcceptLanguage` between `UserAgent` and `AutoReconnect`. If you must use a literal, use field names (`fc.Config{ClientID: ..., TimeoutMs: ...}`) and set every numeric field yourself.

Clients never mutate the `Config` you pass: they work on a copy from `Config.Normalized()`, so one `Config` can be shared. `Normalized()` only fills blank `APIURL`, `StreamingURL`, `TradingAPIDomain`, `TradingWSDomain`, `MaxBatchOrders < 1`, `OTPPollIntervalMs <= 0` and `OTPPollMaxWaitMs <= 0` with defaults; every other zero value stays as it is. The REST client reads the config when `ssi.NewAuth` creates it (proxy, timeout, headers, log level are fixed at that moment).

Fields in declaration order:

| Field | Type | Default from `NewConfig` | Zero value in a struct literal | Valid values and behaviour |
|-------|------|--------------------------|--------------------------------|----------------------------|
| `ClientID` | `string` | the argument | `""` | Your FastConnect client id. Sent as `clientId` on balance and position queries. |
| `APIURL` | `string` | `https://api.ssi.com.vn` (`fc.DefaultAPIURL`) | blank -> default | REST base URL for auth and market data. |
| `StreamingURL` | `string` | `wss://stream.ssi.com.vn/ws/v3` (`fc.DefaultStreamingURL`) | blank -> default | Market data / trading events stream. |
| `TradingAPIDomain` | `string` | `fc.DefaultTradingAPIDomain` (= `DefaultAPIURL`) | blank -> default | Host of the trading REST API (orders, FCO, account, portfolio: paths in `fc.TradingAPIPathPrefixes`). While it equals the default it follows `APIURL`. A bare `host[:port]` gets `https://`; path and trailing slash are dropped; another scheme gives `*ValidationError` (`Config.TradingAPIURL()`). |
| `TradingWSDomain` | `string` | `wss://api.ssi.com.vn/ws/v3/trading` (`fc.DefaultTradingWSDomain`) | blank -> default | Trading WebSocket. A bare `host[:port]` gets `wss://` and `/ws/v3/trading` (`fc.TradingWSPath`); a value with a scheme is used as is (`Config.TradingWSURL()`). `tradingws` accepts only `wss://`. |
| `APIKey` | `string` | `""` | `""` | Secret. Required for every token call. |
| `APISecret` | `string` | `""` | `""` | Secret. Required with `APIKey`. |
| `PrivateKey` | `string` | `""` | `""` | Secret. Base64 text of an XML RSA private key. Needed only to sign state-changing calls (orders, FCO). Missing: REST returns `*ValidationError` ("private_key is required to sign this request"), the trading WebSocket returns `*WebSocketError` ("private_key is required for trading commands that change state"); nothing is sent. Not a valid key: `*ValidationError` ("private_key is not a valid base64-encoded XML RSA key"). |
| `TimeoutMs` | `int` | `60000` (`fc.DefaultTimeoutMs`) | `0` = no overall HTTP request timeout (Go `net/http` semantics; only the fixed 10 s TLS handshake limit remains) and no stream WebSocket handshake timeout | HTTP request timeout and stream WebSocket handshake timeout. `tradingws.TradingWS` uses it as the command timeout and the handshake timeout (10000 when it is not above 0). |
| `MaxRetries` | `int` | `5` (`fc.DefaultMaxRetries`) | `0` = no timeout retry | Most retries after a request timeout of a GET, inside the `MaxGetRetries` budget (one shared budget). POST/PUT/DELETE calls of the SDK services are never retried; only a low-level `transport.Request` with `Retry` set to `true` replays a timeout. The stream also uses it as the number of attempts of the FIRST connect (at least 1). |
| `MaxGetRetries` | `int` | `3` (`fc.DefaultMaxGetRetries`) | `0` = GET retry OFF (timeouts included) | `0..10` (`fc.MaxAllowedGetRetries`). Out of range: the first REST call returns `*ValidationError` ("MaxGetRetries must be between 0 and 10") and sends nothing. Check early with `fc.ValidateMaxGetRetries(n)`. See 2.2. |
| `RetryDelayMs` | `int` | `2000` (`fc.DefaultRetryDelayMs`) | `0` | Base of the timeout retry wait (`RetryDelayMs * 2^(n-1)`, at most 5 s each) and of the stream reconnect backoff (50 ms to 60 s). |
| `RateLimitPerSecond` | `int` | `10` (`fc.DefaultRateLimitPerSecond`) | `0` = unlimited | Your own client-side REST ceiling. The server's advertised `X-RateLimit-Limit` can only lower it. |
| `LogLevel` | `string` | `"INFO"` | `""` = INFO | `DEBUG`, `INFO`, `WARN` (alias `WARNING`), `ERROR`, any case; anything else is INFO. Process-wide (the SDK logger is global) and written to standard error. `DEBUG` also prints one masked request line and one masked response line for every REST call (see 2.4); do not enable it in production. |
| `MaxBatchOrders` | `int` | `20` (`fc.MaxBatchOrders`) | `< 1` -> 20 | Most orders in one batch call (REST and trading WebSocket); a bigger batch is refused locally with `*ValidationError`. 20 is the SDK default; the server code defaults to 50 and the production value is not confirmed. |
| `Proxy` | `string` | `""` | `""` | Proxy URL for REST and the stream WebSocket. Invalid URL: `*ValidationError` ("Proxy is not a valid URL") on the first REST call. The trading WebSocket does not read it (it uses the standard `HTTPS_PROXY` / `HTTP_PROXY` environment variables). |
| `UserAgent` | `string` | `""` | `""` | `User-Agent` for REST and the trading WebSocket upgrade; empty uses `fc.DefaultUserAgent` (a browser-like string; the gateway firewall answers 403 to a bare library one). Also copied into order payloads. |
| `AcceptLanguage` | `string` | `""` | `""` = no header | Opt-in `Accept-Language` header on REST only (not on the WebSockets). One tag: ASCII letters, digits and `-`, at most 35 characters (`fc.MaxAcceptLanguageLength`), for example `vi`, `en`, `en-US`. Anything else (spaces, CR/LF, `,`, `;`, `_`, `*`, non-ASCII): the first REST call returns `*ValidationError` (the message never contains the value). Check early with `fc.ValidateAcceptLanguage(tag)`. The server answers in Vietnamese when the value contains `vi`, otherwise English; 403 (missing scope) and 429 messages are always English. |
| `AutoReconnect` | `bool` | `true` | `false` | The stream reconnects after the server closes or the socket drops. Does not apply to the trading WebSocket (it never reconnects). |
| `OTPPollIntervalMs` | `int` | `5000` (`fc.DefaultOTPPollIntervalMs`) | `<= 0` -> 5000 | Wait between Smart OTP polls. |
| `OTPPollMaxWaitMs` | `int` | `60000` (`fc.DefaultOTPPollMaxWaitMs`) | `<= 0` -> 60000 | Total Smart OTP polling time. |
| `DownloadHosts` | `[]string` | `nil` (empty) | `nil` | Hosts (`host` or `host:port`, port 443 when omitted) that may serve an OHLC file download link, besides the host name and port of `APIURL`. A link is accepted only when both its host and its port match (a link without a port counts as 443 for https). Empty allows only the `APIURL` host name and port. An IP literal is accepted only when that exact host and port are listed here; equal to the `APIURL` host is not enough. At most `fc.MaxDownloadHosts` (16) entries; each ASCII, no scheme, path, user info or space. Invalid: `*ValidationError` on the first REST call; `fc.ValidateDownloadHosts(hosts)` checks early. Set it only in `Config` (there is no option). Needed only when the download server is not at the `APIURL` host and port. |

Methods: `NewConfig(clientID string) *Config`, `(*Config) Normalized() *Config`, `(*Config) TradingAPIURL() (string, error)`, `(*Config) TradingWSURL() string`, `(Config) String() string`, `(Config) GoString() string`.

`Config.String()` / `GoString()` (so `%v`, `%+v`, `%#v`, `%s`) never print the values of `APIKey`, `APISecret`, `PrivateKey` or `Proxy`: each shows only as `***` (set) or `""` (unset). They do **not** print `MaxGetRetries` or `AcceptLanguage`: read those fields directly when you check a configuration. There is no device id setting: order payloads carry a device id read from the operating system.

### 2.2 REST retry and rate limits

- **GET retry (default on):** a GET is retried up to `MaxGetRetries` times (default 3, so at most 4 calls) on HTTP 502, 503, 504, on network connection errors with no response (not TLS/certificate errors) and on timeouts. One budget for the three causes; `0` turns all of it off.
- Wait before a 5xx / connection retry: 0.5 s x 2^(n-1) plus 0-25% jitter. Wait before a timeout retry: `RetryDelayMs` x 2^(n-1), no jitter, also capped by `MaxRetries`. Every wait is at most 5 s and the total wait of one request is at most 15 s (plus the calls themselves, up to `TimeoutMs` each). A valid `Retry-After` on 502/503/504 (whole seconds or a future HTTP date) is honoured up to 10 s.
- **Never retried:** POST, PUT, DELETE, PATCH (orders, cancels, FCO, authentication, OTP), any 4xx, HTTP 500, 429 (it has its own wait), a call whose context was cancelled, errors the SDK does not recognise. When the budget runs out you get the error of the last attempt.
- Each retry logs one INFO line such as `GET retry 1/3 after HTTP 503: waiting 500 ms` (no URL, query, header or token).
- **HTTP 429:** a GET waits (server `Retry-After`, else 1 s doubling: `fc.RateLimitDefaultWaitMs`) up to 3 times (`fc.RateLimitMaxRetries`); a wait longer than 30 s (`fc.RateLimitMaxWaitMs`) is not taken: `*RateLimitError` is returned. Any other method gets `*RateLimitError` at once.
- `transport.RestClient.RateLimit()` returns `RateLimitInfo{Limit, Remaining *int}` of the last response.
- Do not add your own retry loop around SDK GET calls; never add one around state-changing calls (see 8).

### 2.3 Trading WebSocket options (`tradingws.Option`)

Pass them to `tradingws.TradingWS(ctx, auth, opts...)` or `tradingws.NewClient(url, tokenProvider, privateKey, opts...)`.

| Option | Default | Behaviour |
|--------|---------|-----------|
| `WithRequestTimeoutMs(ms int)` | 10000 (`TradingWS` uses `Config.TimeoutMs` when above 0) | Wait for the FIRST response frame of a command. A timeout returns `*fc.WebSocketError` and the command is NOT retried. |
| `WithSignatureEncoding(e SignatureEncoding)` | `EncodingAuto` (`"auto"`) | `EncodingAuto` signs as **hex** (what REST uses). `EncodingHex` = hex. `EncodingBase64` = base64, used **only** when you set it explicitly. No mode ever re-sends a command after a refused signature. |
| `WithHandshakeGraceMs(ms int)` | 500 | After the HTTP 101 upgrade, how long `Connect` waits for a refusal frame (`{"code":401|403|429|500}`). 0 skips. |
| `WithRespectRateLimit(on bool)` | `true` | When the server reports `remaining` 0, hold the next command until `resetMs` (bounded to 0..1 hour, then capped by the next option). |
| `WithMaxRateLimitWaitMs(ms int)` | 2000 | Upper bound of that hold. |
| `WithPingIntervalMs(ms int)` | 30000 | Keep-alive `ping_pong` interval; 0 disables. |
| `WithUserAgent(ua string)` | SDK browser-like UA (`TradingWS` passes `Config.UserAgent`) | `User-Agent` of the upgrade request. |

Per-call option of `SubscribeWithAck`: `WithAckTimeoutMs(ms int)` (`AckOption`), > 0 and at most 2147483647, default the request timeout; out of range gives `*fc.ValidationError` before anything is sent.

### 2.4 DEBUG log of REST requests and responses

**Warning: DEBUG logs contain business data such as order contents and balances even though secrets are masked; do not enable DEBUG in production, and treat DEBUG logs as sensitive.**

- **Enable:** `cfg.LogLevel = "DEBUG"` (any case). The level is process-wide and the lines go to standard error. At any other level (default INFO) nothing extra is printed and no masking work is done. This covers the REST client only, not the WebSockets.
- **Two lines per HTTP send:** a request line `-->` before the request is sent and a response line `<--` after the body was read. Fields, in order: `METHOD`, path (no query), `query="..."` (URL-decoded, masked; `-` when empty), `headers={...}`, `body=...` (`-` when empty), `size=<bytes>`; the response adds `status=<code> ms=<elapsed>`. There is no separate trace-id field: a request or trace id the server sends shows in the response headers when it is one of the shown headers (`X-Request-Id`, `X-Correlation-Id`, `X-Trace-Id`, `Traceparent`, `Request-Id`, `X-Amzn-Requestid`, `X-Amzn-Trace-Id`). A call with no response prints `<-- METHOD path error=<kind> ms=<elapsed>` with a fixed kind (`canceled`, `TLS_verification_error`, `timeout`, `connection_error`, `read_error`); never the error text. A replay of the same call (GET retry, 429 wait) adds ` try=2`, ` try=3`... at the end of its lines.
- **Example** (fake values; each real line also starts with the logger prefix, for example `2026-12-09 19:00:00.123 DEBUG [ssi_sdk.transport.rest]: `. Header names, query parameters and the keys of a body built from a Go map are printed in alphabetical order; every request carries `User-Agent`, and a GET also `Content-Type`):

```text
--> POST /api/v3/trading/order query=- headers={"Accept":"application/json","Authorization":"Bearer [redacted]","Content-Type":"application/json","User-Agent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36","X-Custom":"[redacted]"} body={"account":"***789","code":"[redacted]","price":70000,"quantity":100,"symbol":"VNM"} size=87
<-- POST /api/v3/trading/order status=200 ms=41 size=99 headers={"Content-Length":"99","Content-Type":"application/json","Date":"Wed, 09 Dec 2026 12:19:27 GMT","Set-Cookie":"[redacted]","X-Request-Id":"req-0001"} body={"code":200,"msg":"ok","data":{"orderId":"123456","accountNo":"***789","token":"[redacted]"}}
```

- **OHLC file download** (`DownloadOHLC*`, which makes several requests): every request is printed, tagged `[seg i/N]` (list request i of N planned) and `[file k/M]` (file k of the M files of that segment; a file that already exists is counted but makes no request). A new link asked for during a retry carries both tags, and `try=k` counts the attempts of one file. The list step (`data/file`) is printed in full, masked, with every `dataLink` as `"[redacted]"`. The download step (`data/download`) prints metadata only: no query, no headers, no body, no link, no file name, no content; `size` is the number of bytes written.

```text
--> [seg 1/1] GET /api/v3/data/file query="fromDate=2026/01/05&symbol=SSI&timeFrame=1m&toDate=2026/02/28" headers={"Accept":"application/json","Authorization":"Bearer [redacted]","Content-Type":"application/json","User-Agent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"} body=- size=0
<-- [seg 1/1] GET /api/v3/data/file status=200 ms=84 size=128 headers={"Content-Length":"128","Content-Type":"application/json","Date":"Wed, 09 Dec 2026 12:19:19 GMT"} body={"code":200,"msg":"OK","files":[{"date":"2026-01-05","dataLink":"[redacted]"}]}
--> [seg 1/1][file 1/1] GET /api/v3/data/download query=- headers={} body=- size=0
<-- [seg 1/1][file 1/1] GET /api/v3/data/download status=200 ms=412 size=1048576
```

- **What is masked (replaced by `[redacted]`):**
  - Headers: only an allowlist shows its value (`Content-Type`, `Content-Length`, `Content-Encoding`, `Accept`, `Accept-Language`, `Accept-Encoding`, `User-Agent`, `Retry-After`, `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `Date`, `Cache-Control` and the id headers above); any other header shows its name only. `Authorization` and `Proxy-Authorization` show `Bearer [redacted]` (anything else: `[redacted]`).
  - By name, in JSON, query, path and header values (case, `_`, `-` and spaces ignored, matched as a substring, so a little too much can be masked): password, secret, token (not `tokenType`), key, signature, OTP, PIN, session, authorization, cookie, `dataLink`, transaction id, credential, `clientId`, `deviceId`, `username`, and customer identity or ID-number fields. A sensitive key whose value is an object or array is replaced whole.
  - An account number (`account`, `accountNo`, `accountNumber`, custody and sub-account names) keeps its last 3 characters (`***789`); a value of 3 characters or fewer is masked completely.
  - `Bearer <token>`, a JWT-shaped value and the user info, query and fragment of a URL inside text. Up to 3 layers of escaping (`\uXXXX`, `\"`, `%XX`) are undone for a second scan.
  - Request and response bodies of the authentication endpoints (paths under `/api/v3/auth/`, including token refresh) show `[redacted: auth body]`.
  - The key `code` is masked only in the request body of a call under `/api/v3/trading/` (the FCO code).
  - Business data (symbols, prices, quantities, order ids, balances) is NOT masked.
- **Fail closed:** when masking fails or runs over its 250 ms budget the field shows `[redacted: unable to log body]` (or `[redacted: unable to log headers]`, `[redacted: unable to log query]`; a path shows `[redacted]`). The same for JSON nested more than 64 levels, a body that claims to be JSON but does not parse and names something sensitive, and a request under `/api/v3/trading/` whose JSON does not parse. A line that cannot be built is not printed.
- **Size limits:** path, query, headers and body are each cut to 4096 bytes after masking, with ` [truncated N bytes]` added. A body over 4 MiB is not looked at (`[body skipped: N bytes]`); a body whose `Content-Type` is not JSON, text, XML or a form shows `[binary N bytes]`.
- **Known limits of the masking:**
  - JSON nested through 6 or more levels (a JSON text inside a string of another JSON text; the plain text is level 1) can leave a secret in the query, path or a header (in a body, from 7 levels).
  - A secret that contains an encoded `&` in the query is cut: `token=A%26B` shows as `token=[redacted]&B`.
  - Broken JSON syntax in the query, path or a header (for example `{"token";"V"}`) may not be masked.
  - `Basic <credential>` outside the `Authorization` header is not masked.
  - Prose that contains a sensitive word can be masked too much (`Bearer bonds`, `key: lime pie`).
  - A body that claims to be JSON, does not parse and contains a common word such as `key`, `pin` or `session` is not shown at all.
  - The server's `msg` text and `ResponseBody` of an error are not masked by this feature: server content can reach `Error()` and the ERROR log lines. Do not log `ResponseBody`.

---

## 3. Authentication

### 3.1 Flow

1. `auth := ssi.NewAuth(cfg)` and `defer auth.Close()`.
2. Get a token:
   - Market data only: `auth.Authenticate("")` (no OTP).
   - Trading, portfolio, account, trading events on the stream, trading WebSocket: an OTP is required.
     - OTP code (SMS/email, or a code read from the Smart OTP app): `auth.Authenticate(otp)`. To trigger the OTP first: `auth.RequestOTPTyped()` (returns `*auth.OTPResponse{Message, TransactionID}`; `TransactionID` is set only for Smart OTP).
     - Smart OTP push approval: `r, err := auth.RequestOTPTyped()`, then `auth.EnsureAuthenticated("", r.TransactionID)` polls until the user approves (interval `OTPPollIntervalMs`, budget `OTPPollMaxWaitMs`). With a context: `auth.EnsureAuthenticatedWith(ctx, auth.EnsureOptions{TransactionID: r.TransactionID})` (package `auth`; options `OTP`, `TransactionID`, `PollIntervalMs *int`, `PollMaxRetries *int`). If polling runs out while the transaction is still valid, call again with the same `TransactionID`.
3. Before each batch of REST work in a long-running process, call `auth.EnsureAuthenticated("")`: it returns the valid token, refreshes it when needed, or fails. The REST services do not refresh on their own: a 401 from a REST call is returned to you.
4. Restore a stored token with `auth.SetToken(t)` only if the storage is protected (tokens are secrets).

### 3.2 Rules the code enforces

- `Authenticate(otp, transactionID...)` makes exactly one call to the token endpoint (POST: never retried). Pass at most one of `otp` / `transactionID`; both gives `*AuthenticationError` ("Pass only one of otp or transaction_id, not both").
- Smart OTP not approved yet: `*SmartOTPPendingError` (HTTP 202 / code 401114). Rejected, unknown or foreign transaction (401113, 401115, 401116, `fc.SmartOTPTerminalCodes`): `*SmartOTPRejectedError` (terminal, stop polling).
- `EnsureAuthenticated` order: valid token -> refresh (when the refresh token is usable) -> `otp` -> Smart OTP polling with `transactionID`. With a token that cannot be refreshed and no OTP: `*ReauthenticationRequiredError`. With no token and no OTP / transaction id: `*AuthenticationError`.
- A token counts as expired 30 s before `ExpiresAt` (`fc.TokenExpirySkewMs`); an unknown expiry (`ExpiresAt <= 0`) counts as expired. A refresh token with an unknown expiry gets the benefit of the doubt.
- `Refresh()` makes one call (never retried). Concurrent refreshes in one process are merged into one server call. The server keeps one active session per API key: a login or refresh in another process invalidates this token.
- Refresh codes 401101-401104 and 401106-401108 (`fc.RefreshReauthCodes`) clear the stored token and return `*ReauthenticationRequiredError`: ask the user for a new OTP.
- The stream asks the `TokenManager` for a valid token on every connect and reconnect. After a 401/403 at the handshake or in a refusal frame it forces **one** refresh and tries again; a second 401/403 stops the stream (`ConnectionEvent.State` `"failed"`, `LastError()` set, `Connect` returns the error when it is the first connect).
- `Token`, `TokenRequest`, `RefreshTokenRequest`, `OTPRequest`, `OTPResponse` and `Config` never print secrets through `String()` / `GoString()`.

### 3.3 401 vs 403 and `errors.As`

| Case | Error type |
|------|------------|
| REST 401 (token missing, expired, rejected) | `*fc.AuthenticationError` (`StatusCode` 401) |
| REST 403 (valid token, no scope, for example `403100`; or the gateway refused) | `*fc.ForbiddenError` (embeds `AuthenticationError`) |
| Stream 403 (handshake or `{"code":403}` frame, still there after the one refresh) | `*fc.ForbiddenError` |
| 403 carrying a Smart OTP code (401113/401115/401116) | `*fc.SmartOTPRejectedError` |
| Trading WebSocket 401/403 refusal | `*fc.TradingWSError` with `Status` 401/403 (NOT `*ForbiddenError`) |

`*ForbiddenError`, `*SmartOTPPendingError`, `*SmartOTPRejectedError` and `*ReauthenticationRequiredError` all embed `AuthenticationError` and unwrap to `*AuthenticationError`, so `errors.As(err, &authErr)` matches them too. A plain type assertion or type switch (`err.(*fc.AuthenticationError)`, `case *fc.AuthenticationError:`) does **not** match a 403. Always use `errors.As` and test the most specific type first:

```go
var forbidden *fc.ForbiddenError
var reauth *fc.ReauthenticationRequiredError
var authErr *fc.AuthenticationError
switch {
case errors.As(err, &forbidden): // valid token, missing scope: do not re-authenticate, do not retry
case errors.As(err, &reauth):    // session gone: ask the user for a new OTP
case errors.As(err, &authErr):   // 401: authenticate again
}
```

Retrying a 403 does not help: the API key needs the permission.

---

## 4. Public API reference

Conventions for every table below:

- `acc` = `accountNo string`. Every method returns `error` last; the "Returns" column shows the other value.
- Errors any REST method can return: `*fc.ValidationError` (local check failed, nothing was sent), `*fc.AuthenticationError` (401), `*fc.ForbiddenError` (403), `*fc.RateLimitError` (429), `*fc.APIError` (other API errors; `Code` = server code, `StatusCode` = HTTP status), and for orders `*fc.DuplicateRequestError` (409). A network failure or timeout that the SDK does not map is returned as the standard Go error (for example a `*url.Error`); its text contains the full request URL, query string included (see 8).
- Dates: `yyyy/MM/dd` (Go layout `fc.DateLayout`) or `yyyy/MM/dd HH:mm:ss` (`fc.DateTimeLayout`); years 0001-9999 (year `0000` is refused). A date error shows at most 32 characters of your value, non-printable characters as `?`.
- A method documented as "`nil, nil` when none" returns a nil pointer and a nil error when the server has nothing; check the pointer.

### 4.1 Facade (`ssi` package)

| Function / method | Returns | Notes |
|-------------------|---------|-------|
| `ssi.NewConfig(clientID string)` | `*ssi.Config` | Same as `fc.NewConfig`. |
| `ssi.NewAuth(config *ssi.Config)` | `*ssi.Auth` | Field `TokenManager *auth.TokenManager`. Builds the REST client. |
| `(*Auth) Authenticate(otp string, transactionID ...string)` | `*auth.Token, error` | One call. `""` = no OTP (market data). |
| `(*Auth) EnsureAuthenticated(otp string, transactionID ...string)` | `string, error` | Returns the access token (a secret: do not log). |
| `(*Auth) EnsureAuthenticatedWith(ctx, opts auth.EnsureOptions)` | `string, error` | `ctx` cancels Smart OTP polling. |
| `(*Auth) Refresh()` | `*auth.Token, error` | |
| `(*Auth) RequestOTP()` | `map[string]interface{}, error` | Raw body; prefer `RequestOTPTyped`. |
| `(*Auth) RequestOTPTyped()` | `*auth.OTPResponse, error` | |
| `(*Auth) AccessToken()` | `string` | `""` if not authenticated. Secret. |
| `(*Auth) Token()` / `SetToken(t *auth.Token)` | `*auth.Token` / - | |
| `(*Auth) IsTokenExpired()` / `CanRefresh()` / `HasRefreshToken()` | `bool` | Expired = missing or within 30 s of expiry. |
| `(*Auth) Config()` | `*ssi.Config` | The config passed in; read-only. |
| `(*Auth) Close()` | - | Releases the HTTP connection pool. |
| `ssi.NewData(auth *Auth)` | `*ssi.Data` | Field `MarketData *market.Service`. |
| `ssi.NewTrading(auth *Auth)` | `*ssi.Trading` | Fields `Trading *trading.Service`, `Account *account.Service`, `Portfolio *portfolio.Service`. |
| `ssi.NewStream(auth *Auth)` | `*ssi.Stream` | Field `Streaming *stream.Service`. Token renewal is wired to the `TokenManager`. |
| `(*Stream) Connect()` | `error` | Returns after the first connect; the socket is then supervised. |
| `(*Stream) Disconnect()` | - | Stops pinging and reconnecting, closes the socket. |
| `(*Stream) IsConnected()` | `bool` | |
| `(*Stream) Wait(timeoutMs *int)` | - | Blocks until disconnected or the timeout; `nil` = forever. |
| `ssi.NewClient(cfg)`, `(*Client) Authenticate(otp)`, `Connect()`, `Disconnect()` | | **Deprecated** legacy unified client (fields `TokenManager`, `Account`, `Portfolio`, `MarketData`, `Trading`, `Streaming`). Do not use in new code. |

The trading WebSocket is opened separately with `tradingws.TradingWS(ctx, auth, opts...)` (4.8).

### 4.2 `auth` package

`auth.TokenManager` (safe for concurrent use): `NewTokenManager(rest *transport.RestClient, apiKey, apiSecret string)`, `AccessToken() string`, `Authenticate(otp string, transactionID ...string) (*Token, error)`, `CanRefresh() bool`, `EnsureAuthenticated(otp string, transactionID ...string) (string, error)`, `EnsureAuthenticatedWith(ctx, EnsureOptions) (string, error)`, `HasRefreshToken() bool`, `IsRefreshTokenExpired() bool`, `IsTokenExpired() bool`, `PollSmartOTP(transactionID string, intervalMs, maxRetries int) (*Token, error)` (pending keeps polling; any other error stops), `Refresh() (*Token, error)`, `RequestOTP() (map[string]interface{}, error)`, `RequestOTPTyped() (*OTPResponse, error)`, `SetToken(*Token)`, `Token() *Token`, and the **deprecated** no-op `ConnectRestOnly()` (use `Authenticate("")`).

Helpers: `TokenFromMap(map[string]interface{}) *Token`, `OTPResponseFromMap(map[string]interface{}) OTPResponse`, `(*Token) CanRefresh() bool`, `(*Token) EffectiveExpiresAt() int64` (earlier of access and refresh expiry, epoch seconds; 0 when both unknown). Constants: `auth.SmartOTPPendingStatus` (202), `auth.SmartOTPPendingCode` (401114), `auth.SmartOTPPollMaxRetries` (5), `auth.SmartOTPPollIntervalMs` (5000).

### 4.3 Market data: `market.Service` (`data.MarketData`)

No OTP needed. Every list function returns `*fc.APIError` when the body is an object whose `code` is not 200/204 (number or string), even if it also carries a `data` array; a 204 answer or `{"code":204}` gives an empty list.

| Method | Parameters | Returns | Notes |
|--------|-----------|---------|-------|
| `GetOHLC1Minute`, `GetOHLC3Minute`, `GetOHLC5Minute`, `GetOHLC15Minute`, `GetOHLC1Hour` | `symbol string` | `[]OHLCData` | Latest trading day. |
| `GetOHLC1MinuteHistorical`, `GetOHLC3MinuteHistorical`, `GetOHLC5MinuteHistorical`, `GetOHLC15MinuteHistorical`, `GetOHLC1HourHistorical`, `GetOHLC1DayHistorical` | `symbol, fromDate, toDate string, page, size int` | `[]OHLCData` | One page. `page`, `size` >= 1. A bare date is completed to `00:00:00` / `23:59:59`. Newest bar first. |
| `GetOHLC1WeekHistorical`, `GetOHLC1MonthHistorical` | same | - | **Deprecated**: always `*ValidationError` (server error 400210). Request 1-day bars and aggregate. |
| `GetOHLCAll` | `symbol string, tf Timeframe, q OHLCQuery` | `[]OHLCData` | Every page. `OHLCQuery{FromDate, ToDate string; Size int; Ascending bool}`: dates default to today, `Size` defaults to 1000, `Ascending` returns oldest first. |
| `IterOHLC` | `symbol string, tf Timeframe, q OHLCQuery, yield func(OHLCData) bool` | `error` only | Page after page, newest first; stops at the first empty or short page. Return `false` from `yield` to stop. |
| `DownloadOHLCByDate` | `ctx context.Context, symbol string, tf Timeframe, date, destDir string, opts ...DownloadOption` | `[]OHLCFile` | Parquet file(s) that cover one day (`yyyy/MM/dd`). `tf` is `1m` or `15m`. Same as `DownloadOHLCByRange(date, date)`. See "OHLC file download" below. |
| `DownloadOHLCByRange` | `ctx context.Context, symbol string, tf Timeframe, fromDate, toDate, destDir string, opts ...DownloadOption` | `[]OHLCFile` | Files for `fromDate`..`toDate` (`yyyy/MM/dd`, inclusive; `toDate` not after today in Vietnam). `tf` is `1m` or `15m`. |
| `DownloadOHLCByYear` | `ctx context.Context, symbol string, tf Timeframe, year int, destDir string, opts ...DownloadOption` | `[]OHLCFile` | Files of one calendar year; the current year stops at today in Vietnam, a later year is refused. `tf` is `1m` or `15m`. |
| `DownloadOHLCDailyHistory` | `ctx context.Context, symbol, destDir string, opts ...DownloadOption` | `[]OHLCFile` | The single `1d` file: all daily history of the symbol. The only way to get `1d` files. |
| `GetIndexes()` | - | `[]MarketIndexes` | |
| `GetIndexesByBoard` | `board Board` | `[]MarketIndexes` | |
| `GetIndexSummary` | `index string` | `*MarketIndexSummary` | `nil, nil` when none. |
| `GetIndexSummaryHistorical` | `index, tradingDate string` | `*MarketIndexSummary` | `tradingDate` checked locally (`yyyy/MM/dd`, real date). `nil, nil` when none. |
| `GetBoardSummary` | `board Board` | `*MarketIndexSummary` | `nil, nil` when none. |
| `GetBoardSummaryHistorical` | `board Board, tradingDate string` | `*MarketIndexSummary` | Same date check. |
| `GetSecuritiesInfo` | `symbol string` | `*SecuritiesInfo` | `nil, nil` when none. |
| `GetSecuritiesInfoByIndex` | `index string` | `[]SecuritiesInfo` | |
| `GetSecuritiesInfoByBoard` | `board Board` | `[]SecuritiesInfo` | |
| `GetSecuritiesSummary` | `symbol string` | `[]SecuritiesSummary` | |
| `GetSecuritiesSummaryHistorical` | `symbol, fromDate, toDate string` | `[]SecuritiesSummary` | `yyyy/MM/dd`. |
| `GetSecuritiesSummaryByIndex` | `index string` | `[]SecuritiesSummary` | |
| `GetSecuritiesSummaryByIndexHistorical` | `index, fromDate, toDate string` | `[]SecuritiesSummary` | `yyyy/MM/dd`. |
| `GetMasterData()` | - | `[]MasterData` | Today's ceiling / floor / reference prices of all symbols; every page fetched. |
| `GetMasterDataHistorical` | `fromDate, toDate string` | `[]MasterData` | `yyyy/MM/dd`. |
| `GetCorporateActions` | `opts ...CorporateActionsOption` | `[]CorporateAction` | Today; every page fetched. |
| `GetCorporateActionsHistorical` | `fromDate, toDate string, opts ...CorporateActionsOption` | `[]CorporateAction` | `yyyy/MM/dd`, `toDate` at most 5 days after `fromDate`; every page fetched. |

Options: `market.WithCorporateActionsSymbol(symbol string)` (alphanumeric, at most 20 characters; default all securities), `market.WithCorporateActionsLanguage(language string)` (`"vn"` default, or `"en"`). Constructor: `market.NewService(rest *transport.RestClient)`. Parsers: `OHLCDataFromList`, `MarketIndexesFromList`, `MarketIndexSummaryFromList`, `SecuritiesInfoFromList`, `SecuritiesSummaryFromList`, `MasterDataFromList`, `CorporateActionsFromList` (all `func([]interface{}) []T`), `DownloadDataFromMap` (deprecated). Request types with `ToMap() map[string]string`: `OHLCRequest`, `MarketIndexesRequest`, `MarketIndexSummaryRequest`, `SecuritiesInfoRequest`, `SecuritiesSummaryRequest`, `MasterDataRequest`, `CorporateActionsRequest`, `DownloadDataRequest` (deprecated). `BoardFromValue(raw string) (Board, bool)`, `AllowedTimeframes map[Timeframe]bool`.

**OHLC file download.** Not checked against the real server (built from the FastConnect source code of this version). Rules the code enforces:

- Timeframe: `1m` and `15m` for `DownloadOHLCByDate` / `ByRange` / `ByYear`; `1d` is refused there with `*ValidationError` and comes only from `DownloadOHLCDailyHistory`. The SDK asks the server for one-time links itself and downloads them; you never see a link.
- The SDK saves each Parquet file exactly as the server sends it and does not read it. A `1m` file is a whole Monday-Sunday week, a `15m` file a whole calendar month, the `1d` file all history, so a file can hold rows outside the range you asked for: filter them yourself. No data in the range: empty slice, no error.
- Arguments (checked before anything is sent or written, `*ValidationError`): `symbol` 1-12 ASCII letters/digits (upper-cased); dates `yyyy/MM/dd`, real dates, `fromDate` not after `toDate`, `toDate` not after today in Vietnam (UTC+7); `year` from 1 to the current year; `destDir` not empty or blank. A `1m` range longer than two months is split into several `data/file` requests (one per part); `15m` and `1d` always need one. `WithMaxRequests` (default 60) caps only that planned count: a call that needs more is refused before anything is sent, and a new link asked for during a retry is not counted. The current year stops at today (Vietnam time).
- Options (last argument, `...market.DownloadOption`): `WithOverwrite(bool)` default `false`; `WithMaxFileBytes(int64)` default 2 GiB; `WithMaxRequests(int)` default 60; `WithFileDeadline(time.Duration)` default 30 minutes per file (all attempts, waits and new links together; when it runs out the call stops with `*APIError`, no retry). A value of 0 or less: `*ValidationError`.
- Files: created in `destDir` (made when missing) under names the SDK builds (`SYMBOL_1m_ddMMyyyy.parquet`, `SYMBOL_15m_MMyyyy.parquet`, `SYMBOL.parquet`), mode `0600` (applies on Unix only), written to a hidden `.part` file and renamed when complete. A `.part` file can stay behind only if the process is killed. With `WithOverwrite(false)` an existing file is kept (`AlreadyExisted = true`, nothing downloaded), so the file of the current period (this week, this month, the `1d` file) can lack the newest data: pass `WithOverwrite(true)` to refresh it. A destination that exists and is not a regular file, or an unusable `destDir`: `*ValidationError`.
- Files are downloaded one after the other. The first failure stops the call and returns no files (not even the finished ones); finished files stay on disk, so running the same call again with overwrite off continues. Cancel with `ctx` (`ctx.Err()` is returned).
- Security: the download link carries a token, so the SDK never logs it, returns it or puts it in an error, and never gives you the link. The access token is sent only to a link whose host and port match `APIURL`, or to a host and port listed in `Config.DownloadHosts` (an IP literal only when that exact host and port are listed). Redirects are not followed. A TLS or certificate error is not retried. Do not turn off TLS verification to work around it.
- Errors: `*ValidationError` for bad input and an unusable destination; `*APIError` for server, size-limit and file-deadline failures, for a connection failure in the download step, and for a failed write of the received bytes into the temporary file (a network failure in the `data/file` list step is not an `*APIError`: it is an error with the fixed text `GET /api/v3/data/file failed: <connection error|timeout|TLS verification error|canceled>`, see 8 rule 3); `*ForbiddenError` / `*RateLimitError` as usual. A local file failure in the other steps (cannot create the temporary file in `destDir`, cannot inspect an existing destination file, refusing an unsafe file name or a file path that resolves outside `destDir`, cannot flush, close or move the finished file into place) is a plain `*SSIError`, not `*ValidationError` and not `*APIError`. The name is built by the SDK, so the name and path refusals are safety checks, not something your input normally triggers: `errors.As` to those two does not match it, and it is not retried. Server codes: `403214` (token wrong, expired or used) gets one new link, then `*ForbiddenError`; `429212` (too many parallel downloads) waits (`Retry-After`, else 1 s doubling, over 30 s it is returned) and retries the same link; any other 429 is `*RateLimitError` and final; `503207` (token state unknown) and a broken transfer retry after a backoff with a new link; `404214` (file not found) is a final `*APIError`. At most 3 attempts per file. A `files` list that is missing or null in the answer is an error.

### 4.4 Account and portfolio (`trading.Account`, `trading.Portfolio`)

`account.Service` (`account.NewService(rest)`):

| Method | Returns | Notes |
|--------|---------|-------|
| `GetAccountInfo()` | `[]account.Account` | `{"code":204}` gives an empty list. |

`portfolio.Service` (`portfolio.NewService(rest, clientID string)`):

| Method | Parameters | Returns | Notes |
|--------|-----------|---------|-------|
| `GetEquityBalance` | `acc` | `*EquityAccountBalance` | `nil` when the account has no equity section. See the `HasXxx` flags in 5.3. |
| `GetDerivativeBalance` | `acc` | `*DerivativeAccountBalance` | `nil` when none. |
| `GetEquityPositions` | `acc` | `[]EquityPosition` | `nil` when none. |
| `GetDerivativePositions` | `acc` | `*AllDerivativePosition` | Open and closed; `nil` when none. |
| `GetOpenDerivativePositions` / `GetClosedDerivativePositions` | `acc` | `[]DerivativePosition` | |
| `GetEquityPositionsWithOptions`, `GetDerivativePositionsWithOptions`, `GetOpenDerivativePositionsWithOptions`, `GetClosedDerivativePositionsWithOptions` | `acc, opts ...PositionOption` | same as without options | `portfolio.WithQuerySummary(bool)`; default `true`; passed to the server unchecked. |
| `GetEquityPPMMR` | `acc` | `*EquityPPMMR` | `nil` when none. |
| `GetDerivativePPMMR` | `acc` | `*DerivativePPMMR` | `nil` when none. |
| `GetTodayOrders` | `acc` | `[]Order` | |
| `GetTodayOrdersWithOptions` | `acc, opts ...OrderBookOption` | `[]Order` | `portfolio.WithSymbol(s)`, `portfolio.WithOrderStatus(s)`: blank is not sent; passed to the server unchecked. |
| `GetHistoricalOrders` | `acc, fromDate, toDate string` | `[]Order` | `yyyy/MM/dd`. Required, but format and range are NOT checked locally (server answers 400004 / 400009). |
| `GetHistoricalOrdersWithOptions` | `acc, fromDate, toDate string, opts ...OrderBookOption` | `[]Order` | Same. |

Parsers and request types: `AccountsFromList`, `AccountTypeFromValue`; `AccountBalanceFromMap`, `EquityAccountBalanceFromMap`, `DerivativeAccountBalanceFromMap`, `EquityPositionFromList`, `DerivativePositionFromList(data, accountNo)`, `AllDerivativePositionFromAny(data, accountNo)`, `PositionFromMap(data, accountNo)`, `EquityPPMMRFromMap`, `DerivativePPMMRFromMap`, `PPMMRFromMap`, `OrderFromMap(data, accountNo)`, `OrderBookFromMap`; `AccountBalanceRequest`, `PositionsRequest`, `PPMMRRequest`, `OrderBookRequest` (each `ToMap() map[string]string`).

### 4.5 Orders over REST: `trading.Service` (`trading.Trading`)

Constructor: `trading.NewService(rest *transport.RestClient, privateKey string)`. Every state-changing call is signed (hex) with `Config.PrivateKey` and sent **once** (POST/PUT/DELETE: never retried by the SDK). Option: `trading.WithClientRequestID(id string)` (`OrderOption`): your idempotency key, at most 20 characters (`fc.MaxClientRequestIDLength`); generated when omitted. Re-using a key on the same day gives `*fc.DuplicateRequestError` (409).

| Method | Parameters | Returns |
|--------|-----------|---------|
| `PlaceOrder` | `acc, symbol string, side OrderSide, quantity int, price float64, orderType OrderType, opts ...OrderOption` | `*PlaceOrderResponse` |
| `PlaceLimitOrder` | `acc, symbol string, side OrderSide, quantity int, price float64, opts ...OrderOption` | `*PlaceOrderResponse` |
| `PlaceMarketOrder` / `PlaceATOOrder` / `PlaceATCOrder` | `acc, symbol string, side OrderSide, quantity int, opts ...OrderOption` | `*PlaceOrderResponse` |
| `ModifyOrderPrice` | `acc, clientRequestID string, price float64` | `*ModifyOrderResponse` |
| `ModifyOrderPriceByOrderID` | `acc, orderID string, price float64` | `*ModifyOrderResponse` |
| `ModifyOrderQuantity` | `acc, clientRequestID string, quantity int` | `*ModifyOrderResponse` |
| `ModifyOrderQuantityByOrderID` | `acc, orderID string, quantity int` | `*ModifyOrderResponse` |
| `CancelOrder` | `acc, clientRequestID string` | `*CancelOrderResponse` |
| `CancelOrderByOrderID` | `acc, orderID string` | `*CancelOrderResponse` |
| `PlaceBatchOrders` | `orders []BatchPlaceOrderItem` | `*BatchOrderResponse` |
| `CancelBatchOrders` | `orders []BatchCancelOrderItem` | `*BatchOrderResponse` |
| `GetMaxBuySell` | `acc, symbol string, price *float64` | `*MaxBuySellResponse` (`nil` price = market price; a given price must be positive) |
| `GetMaxBuySellAtMarketPrice` | `acc, symbol string` | `*MaxBuySellResponse` |

Local rules (a failure is `*ValidationError`, nothing sent): quantity is a positive integer; `LO` and `PLO` need `price > 0`; market-priced types (ATO, ATC, MTL, MP, MOK, MAK) send price `"0"`; prices go out as plain decimal strings (never exponent notation), in VND; a modify changes either price or quantity; a cancel needs exactly one id; a batch holds 1..`Config.MaxBatchOrders` items and is validated as a whole (one bad item rejects the batch); a `BatchCancelOrderItem` needs `AccountNo` plus exactly one of `OrderID` / `ClientRequestID`. A missing or invalid `PrivateKey` is `*ValidationError`. The batch request carries a `BatchRequestID` (unused today, else 409) and `BatchRequestTime` (now, epoch ms; outside the replay window the server answers 400111).

`trading.PayloadBuilder` (`NewPayloadBuilder(cfg *fc.Config)`) builds the validated JSON text without sending it: `PlaceOrder(acc, symbol, side, quantity, price, orderType, clientRequestID) (string, error)`, `ModifyOrder(acc, orderID, clientRequestID string, price *float64, quantity *int)`, `CancelOrder(acc, orderID, clientRequestID)`, `BatchPlace([]BatchPlaceOrderItem)`, `BatchCancel([]BatchCancelOrderItem)`, `FCOPlace(FCOParamsRequest)` (fills identity fields of `p`), `FCOCancel(fcoID, code)`, `FCOListParams(*FCOListRequest) (map[string]interface{}, error)`. REST and the trading WebSocket use the same builders, so both enforce the same rules.

### 4.6 Conditional orders (FCO) over REST: `trading.Service`

Option: `trading.WithOTPCode(code string)` (`FCOOption`): the one-time code when the account requires it for the command. Dates when **placing**: `yyyy/MM/dd HH:mm:ss` (time required), `fromDate <= toDate`, window at most 31 days. Dates when **listing** (`GetFcoByDate`, and `ListFCO` on the trading WebSocket): date only `yyyy/MM/dd`; a value with a time returns `*ValidationError` before anything is sent (the time is never cut); empty = no filter on that side. `price`, `tpPrice`, `slPrice` (type `interface{}`) take a number or an `OrderType` word (for example `trading.OrderTypeMTL`); with a word the matching slip is ignored / 0.

| Method | Parameters | Returns |
|--------|-----------|---------|
| `PlaceFcoGtd` | `acc, symbol string, side OrderSide, quantity int, price interface{}, priceSlip float64, fromDate, toDate string, opts ...FCOOption` | `*FCOPlaceResponse` |
| `PlaceFcoStop` | `acc, symbol, side, quantity, stopPrice float64, operator FCOOperator, fromDate, toDate, opts...` | `*FCOPlaceResponse` (price sent as MTL, no slip) |
| `PlaceFcoStopLimit` | `acc, symbol, side, quantity, price interface{}, priceSlip, stopPrice float64, operator FCOOperator, fromDate, toDate, opts...` | `*FCOPlaceResponse` |
| `PlaceFcoTrailingStop` | `acc, symbol, side, quantity, activePrice, trailingAmount float64, fromDate, toDate, opts...` | `*FCOPlaceResponse` |
| `PlaceFcoTrailingStopLimit` | `acc, symbol, side, quantity, activePrice, trailingAmount, priceSlip float64, fromDate, toDate, opts...` | `*FCOPlaceResponse` |
| `PlaceFcoOco` | `acc, symbol, side, quantity, tpActivePrice, slActivePrice float64, tpPrice, slPrice interface{}, tpSlip, slSlip float64, fromDate, toDate, opts...` | `*FCOPlaceResponse` |
| `PlaceFcoBullBear` | `acc, symbol, side, quantity, price interface{}, priceSlip float64, tpActivePrice, slActivePrice float64, tpPrice, slPrice interface{}, tpSlip, slSlip float64, fromDate, toDate, opts...` | `*FCOPlaceResponse` |
| `CancelFco` | `fcoID string, opts ...FCOOption` | `*FCOCancelResponse` |
| `GetFcoByAccountNo` | `acc string, pageIndex, pageSize int` | `*FCOListResponse` |
| `GetFcoBySymbol` | `acc, symbol string, pageIndex, pageSize int` | `*FCOListResponse` |
| `GetFcoByStatus` | `acc string, status FCOStatus, pageIndex, pageSize int` | `*FCOListResponse` |
| `GetFcoByStatuses` | `acc string, statuses []FCOStatus, pageIndex, pageSize int` | `*FCOListResponse` (repeated `processStatus` key) |
| `GetFcoByDate` | `acc, fromDate, toDate string, pageIndex, pageSize int` | `*FCOListResponse` (dates only) |
| `GetFcoById` | `acc, fcoID string` | `*FCOInfo` (`nil, nil` when it does not exist) |
| `GetFcoOrderBook` | `fcoID string, pageIndex, pageSize int` | `*FCOOrderBookResponse` (page defaults 1 / 10) |
| `GetFcoStatusHistory` | `fcoID string` | `[]FCOStatusHistoryItem` |

Paging: `pageIndex` is 1-based; page numbers are sent only when > 0. `PagesCount` from the server can miss the last partial page: page until a page comes back empty, or use `ItemsCount`.

Params types for `PayloadBuilder.FCOPlace` and `tradingws.Service.PlaceFCO` (`FCOParamsRequest` interface, method `ToJSON() (string, error)`): `GTDParams`, `StopParams` (also stop-limit through `FCOType`), `TrailingStopParams` (also trailing-stop-limit), `OCOParams`, `BullBearParams`. Other helpers: `FCOCancelRequest`, `PlaceOrderRequest`, `ModifyOrderRequest`, `CancelOrderRequest`, `BatchOrderRequest` (each `ToJSON()` = the exact body that is signed); `FCOListRequest.ToQuery() url.Values`; `FCOOrderBookRequest.ToMap()`; `MaxBuySellRequest.ToMap() (map[string]string, error)`; parsers `PlaceOrderResponseFromMap`, `ModifyOrderResponseFromMap`, `CancelOrderResponseFromMap`, `BatchOrderResponseFromMap`, `MaxBuySellResponseFromMap(data, symbol)`, `FCOPlaceResponseFromMap`, `FCOCancelResponseFromMap`, `FCOInfoFromMap`, `FCOInfoSliceFromList`, `FCOListResponseFromMap`, `FCOOrderFromMap`, `FCOOrderSliceFromList`, `FCOOrderBookResponseFromMap`, `FCOParamsFromMap`, `FCOStatusHistoryFromMap`, `ParseFCOCommon`.

### 4.7 Streaming: `stream.Service` (`s.Streaming`)

Constructor: `stream.NewService(ws *transport.WebSocketClient)` (the facade `ssi.NewStream` does it for you). All `Subscribe*` / `Unsubscribe*` methods return `error` (`*fc.ValidationError` for a bad topic, before anything is sent; `*fc.WebSocketError` when the socket is not usable). `onResponse transport.MessageHandler` receives the ack frame; `nil` is allowed. Subscribing is fire-and-forget: data arrives on the callbacks below.

Connection and state:

| Method | Returns | Notes |
|--------|---------|-------|
| `Connect()` | `error` | Opens the socket; returns after the first connect (up to `Config.MaxRetries` attempts, at least 1). Then supervised (7.2). |
| `Disconnect()` | - | Stops the ping loop, closes the socket, stops reconnecting, forgets subscriptions. |
| `IsConnected()` | `bool` | |
| `Wait(timeoutMs *int)` | - | `nil` = until closed. |
| `LastError()` | `error` | The error that ended the supervisor, or `nil`. |
| `ReconnectCount()` | `int` | Re-opens after the first connect. |
| `LastCloseInfo()` | `*transport.CloseInfo` | `nil` before the first server close and after a new `Connect`; kept across automatic reconnects. |
| `ListSubscription(timeoutMs int)` | `map[string][]string, error` | `{"trading": [...], "data": [...]}`; `timeoutMs <= 0` = 5000. |
| `UnsubscribeAll()` | `map[string][]string, error` | Asks the server, removes exactly that, returns what was removed. |
| `Ping(onResponse transport.MessageHandler, intervalMs *int)` | `error` | One ping, or with non-nil `intervalMs` a background loop (replaces an earlier loop; ends when a send fails). |
| `StopPingLoop()` | - | |

Callbacks (each `nil` clears it; one handler per kind):

| Setter | Receives |
|--------|----------|
| `SetOnData(func(interface{}))` | Every DATA message: a typed pointer (`*TradeMessage`, `*QuoteMessage`, `*IntervalMessage`, `*IndexTickMessage`, `*ForeignRoomMessage`, `*OddLotMessage`, `*PutMessage`, `*MarketDataMessage`, `*MarketStatusMessage`, `*MarketFlagMessage`, `*IndexSummaryMessage`) or the raw `map[string]interface{}` for a frame without a model. |
| `SetOnTrading(func(interface{}))` | Every TRADING message: `*OrderStatusMessage`, `*OrderMatchMessage`, `*PortfolioMessage`, `*FCOOrderUpdateMessage`, or the raw map for an unknown `eventType`. |
| `SetOnHeartbeat(func(*HeartbeatMessage))` | HEARTBEAT channel. |
| `SetOnMarketFlag(func(*MarketFlagMessage))` | Only market flags (subscribe with `SubscribeMarketFlag`). |
| `SetOnIndexSummary(func(*IndexSummaryMessage))` | Only index summaries. |
| `SetOnOrder(func(*OrderStatusMessage))` | Only order status. |
| `SetOnOrderMatch(func(*OrderMatchMessage))` | Only fills (same subscription as order status). |
| `SetOnPortfolio(func(*PortfolioMessage))` | Only position updates. |
| `SetOnConnection(func(transport.ConnectionEvent))` | State: `"connected"`, `"reconnected"`, `"disconnected"`, `"failed"`. |
| `SetOnClose(func(transport.CloseInfo))` | Once per socket the server closed or that dropped (7.1). |

FCO updates arrive on `order.<account>` as `*stream.FCOOrderUpdateMessage` through `SetOnTrading`; there is no separate FCO subscribe. Typed callbacks subscribe nothing by themselves.

Subscribe / unsubscribe (topics in 7.2; `symbols` and `indices` are `[]string`, `boards` is `[]market.Board`, `interval` is `market.Timeframe`, `h` is the `onResponse` handler):

| Subscribe | Unsubscribe | Topics sent |
|-----------|-------------|-------------|
| `SubscribeSymbolTrade(symbols, h)`, alias `SubscribeTrades` | `UnsubscribeSymbolTrade(symbols)`, `UnsubscribeTrades` | `trade.<symbol>` |
| `SubscribeSymbolQuote(symbols, h)`, alias `SubscribeQuotes` | `UnsubscribeSymbolQuote`, `UnsubscribeQuotes` | `quote.<symbol>` |
| `SubscribeSymbolRoom(symbols, h)`, alias `SubscribeForeignRoom` | `UnsubscribeSymbolRoom`, `UnsubscribeForeignRoom` | `room.<symbol>` |
| `SubscribeSymbolOddLot(symbols, h)`, alias `SubscribeOddLot` | `UnsubscribeSymbolOddLot`, `UnsubscribeOddLot` | `oddlot.<symbol>` |
| `SubscribeSymbolPutThrough(symbols, h)`, alias `SubscribePutThrough` | `UnsubscribeSymbolPutThrough`, `UnsubscribePutThrough` | `put.<symbol>` |
| `SubscribeSymbolOhlcv(symbols, interval, h)`, alias `SubscribeCandles` | `UnsubscribeSymbolOhlcv(symbols, interval)`, `UnsubscribeCandles` | `trade.<symbol>@tick`, `@1m` or `@5m` |
| `SubscribeSymbol(symbols, h)` | `UnsubscribeSymbol` | trade + quote + room of the symbols |
| `SubscribeBoard(boards, h)`, alias `SubscribeExchangeTrades` | `UnsubscribeBoard`, `UnsubscribeExchangeTrades` | `trade.<board>@*`, `quote.<board>@*`, `room.<board>@*` |
| `SubscribeIndex(indices, h)`, alias `SubscribeIndexConstituents` | `UnsubscribeIndex`, `UnsubscribeIndexConstituents` | `trade/quote/room.<index>@*` (the constituents) |
| `SubscribeIndexTrade(indices, interval, h)`, alias `SubscribeIndexTicks` | `UnsubscribeIndexTrade(indices, interval)`, `UnsubscribeIndexTicks` | `trade.index.<code>` (the index itself; with `1m`/`5m` as candles, concrete codes only). `UPCOMINDEX` is sent as `HNXUPCOMINDEX`. |
| `SubscribeIndexSummary(indices, h)` | `UnsubscribeIndexSummary` | `indexsummary.<code>` |
| `SubscribeMarket(symbols, h)`, alias `SubscribeMasterData` | `UnsubscribeMarket`, `UnsubscribeMasterData` | `market.<symbol or board>` (ceiling / floor / reference) |
| `SubscribeMarketFlag(h)`, alias `SubscribeSessionFlag` | `UnsubscribeMarketFlag()`, `UnsubscribeSessionFlag()` | `market.flag` |
| `SubscribeOrderStatus(accountNo, h)`, alias `SubscribeOrders` | `UnsubscribeOrderStatus(accountNo)`, `UnsubscribeOrders` | `order.<account>` (status, fills, FCO events); `""` = all accounts (`*`) |
| `SubscribePortfolio(accountNo, h)`, alias `SubscribePositions` | `UnsubscribePortfolio(accountNo)`, `UnsubscribePositions` | `portfolio.<account>` (derivative positions); `""` = all accounts (`*`) |

Package functions: `stream.BuildTopic(topicType, filter string, interval market.Timeframe) (string, error)`, `stream.BuildTopics(topicType string, filters []string, interval market.Timeframe) ([]string, error)` (one topic per filter; an empty list is an error), `stream.ParseDataMessage(frame map[string]interface{}) interface{}`, `stream.ParseTradingMessage(frame map[string]interface{}) interface{}` (both take the whole frame), and one parser per message type: `TradeMessageFromMap`, `QuoteMessageFromMap`, `IntervalMessageFromMap`, `IndexTickMessageFromMap`, `ForeignRoomMessageFromMap`, `OddLotMessageFromMap`, `PutMessageFromMap`, `MarketDataMessageFromMap`, `MarketStatusMessageFromMap`, `MarketFlagMessageFromMap`, `IndexSummaryMessageFromMap(data, topic)`, `HeartbeatMessageFromMap`, `OrderStatusMessageFromMap`, `OrderMatchMessageFromMap`, `PortfolioMessageFromMap`, `FCOOrderUpdateMessageFromMap`. `RequestMessage{Method, Channel, Topics}.ToMap()`.

### 4.8 Trading WebSocket: `tradingws` package

Opt-in: the `Trading` / `Stream` facades never connect to it. Open it with `tradingws.TradingWS(ctx, auth, opts...) (*Service, error)` (token from the `TokenManager` on every connect; the caller must `Close` the service), or build it yourself: `tradingws.NewClient(rawURL string, tokenProvider func() (string, error), privateKey string, opts ...Option) (*Client, error)` with `rawURL = cfg.TradingWSURL()` (`wss://` only), then `client.Connect(ctx)`, then `tradingws.NewService(client, cfg)`.

`Service` methods (all take `ctx context.Context` first; each sends exactly **one** frame and is never retried):

| Method | Parameters after `ctx` | Returns | Notes |
|--------|------------------------|---------|-------|
| `PlaceOrder` | `acc, symbol string, side trading.OrderSide, quantity int, price float64, orderType trading.OrderType, clientRequestID string` | `*trading.PlaceOrderResponse` | `order.place`, signed. Empty `clientRequestID` = generated; a reused key is refused (409). Ack status is `PD`; the outcome arrives as an order event. |
| `AmendOrder` | `acc string, price *float64, quantity *int, orderID, clientRequestID string` | `*trading.ModifyOrderResponse` | `order.amend`; price or quantity (not both); exactly one id. |
| `CancelOrder` | `acc, orderID, clientRequestID string` | `*trading.CancelOrderResponse` | `order.cancel`; exactly one id. |
| `PlaceBatchOrders` | `orders []trading.BatchPlaceOrderItem` | `*trading.BatchOrderResponse` | `order.batchNew`. `Results[i].Success` is true only for the JSON boolean `true` and only means the server accepted that order. A malformed `result` gives empty `Results`, no error. |
| `CancelBatchOrders` | `orders []trading.BatchCancelOrderItem` | `*trading.BatchOrderResponse` | `order.batchCancel`; same semantics. |
| `BatchNewOrders` / `BatchCancelOrders` | same | `*Response` | Raw-frame versions. |
| `PlaceFCO` | `params trading.FCOParamsRequest` | `*trading.FCOPlaceResponse` | `fco.place`, signed. |
| `CancelFCO` | `fcoID, code string` | `*trading.FCOCancelResponse` | `fco.cancel`, signed; `code` = OTP when required, omitted when empty. |
| `ListFCO` | `req *trading.FCOListRequest` | `*Response` | `fco.list`; at most one `ProcessStatus`; dates only `yyyy/MM/dd`. |
| `FCOOrderBook` | `fcoID string, pageIndex, pageSize int` | `*Response` | `fco.orderbook`; page defaults 1 / 10. |
| `FCOStatusHistory` | `fcoID string` | `*Response` | `fco.statusHistory`. |
| `QueryOrderBook` | `q OrderBookQuery` | `*Response` | `AccountNo`, `FromDate`, `ToDate` (`yyyy/MM/dd`, from <= to) REQUIRED; missing, blank or malformed: `*fc.ValidationError`, no frame sent. |
| `QueryPosition` | `acc string, querySummary bool` | `*Response` | |
| `QueryMaxBuySell` | `acc, symbol string, price *float64` | `*Response` | `nil` price = server reference price. |
| `QueryAccountBalance` | `acc string` | `*Response` | |
| `QueryPPMMRAccount` | `acc string` | `*Response` | |
| `Command` | `method string, params interface{}` | `*Response` | Any command; a state-changing method is signed. |
| `SubscribeOrderEventsWithAck` / `SubscribePortfolioEventsWithAck` | `acc string, opts ...AckOption` | `*SubscribeAckResult` | Waits for the ack (7.3). One account, no wildcard or list. |

Without `ctx`: `SubscribeOrderEvents(acc) error`, `SubscribePortfolioEvents(acc) error` (do not wait), `UnsubscribeOrderEvents(acc) error`, `UnsubscribePortfolioEvents(acc) error`, `UnsubscribeAllEvents() error`, `Client() *Client`, `Close()`, `SetOnClose(func(transport.CloseInfo))`, `LastCloseInfo() *transport.CloseInfo`.

Token scopes: `tradingws:order:post` / `:put` / `:delete` (place / amend / cancel, batch), `tradingws:fco:post` / `:delete` / `:get`, `tradingws:position:get`, `tradingws:maxBuySell:get`, `tradingws:accountBalance:get`, `tradingws:ppmmrAccount:get`, `tradingws:orderBook:get`. A missing scope is refused with 403 (`*fc.TradingWSError`). Rate limits from the server code: 50 commands per window for orders, 100 for queries.

`Client` methods: `Connect(ctx) error`, `Close()` (safe twice), `IsConnected() bool`, `Request(ctx, method string, params interface{}) (*Response, error)` (first frame), `RequestStream(ctx, method, params) (*Call, error)` (every frame with that id; read with `Call.Next(ctx, timeoutMs int) (*Response, error)`, release with `Call.Close()`), `Subscribe(channel string, topics []string) error`, `SubscribeWithAck(ctx, channel string, topics []string, opts ...AckOption) (*SubscribeAckResult, error)`, `Unsubscribe(channel string, topics []string) error` (no topics = all on the channel), `Ping() error`, `RateLimit() map[string]interface{}` (copy of the last quota), `Rejection() *fc.TradingWSError` (refusal after the upgrade; keeps the server text), `SetOnEvent(func(map[string]interface{}))` (frames without a command id: events and plain acks; a panic is recovered), `SetOnClose(func(transport.CloseInfo))`, `LastCloseInfo() *transport.CloseInfo`.

Package functions: `BuildCommand(method, paramsText, privateKey, requestID string, timestampMs int64, encoding string) (string, error)`, `IsMutating(method string) bool`, `IsRejection(frame) bool`, `RejectionError(frame) *fc.TradingWSError`, `Unwrap(frame, encodingHint string) (map[string]interface{}, error)`, `ResponseFromFrame(frame) *Response`, `TradingEventFromFrame(frame) *TradingEvent` (nil when the frame has no string `channel` and `topic`), `TradingEventKindOf(topic string) TradingEventKind`.

### 4.9 Root package (`fc`) helpers and `transport`

Validators (return `*fc.ValidationError`; nothing is sent): `ValidateMaxGetRetries(n int) error`, `ValidateAcceptLanguage(tag string) error`, `ValidateDownloadHosts(hosts []string) error`, `ParseDateArg(value, fieldName string, allowTime, timeRequired bool) (time.Time, error)`, `RequireDateRange(from, to string, allowTime, timeRequired bool, maxDays int) error` (`maxDays <= 0` = no cap), `RequireNonEmpty(value, fieldName string)`, `RequireEmpty(value, fieldName string)`, `RequireExactlyOne(first, second, firstName, secondName string)`, `RequireIn(value string, allowed []string, fieldName string)`, `RequirePositive(value float64, fieldName string)`, `RequireNonNegative(value float64, fieldName string)`, `RequireSymbol(value, fieldName string)`. Error constructors (useful in tests): `NewSSIError`, `NewAPIError`, `NewAuthenticationError`, `NewForbiddenError`, `NewRateLimitError`, `NewReauthenticationRequiredError`, `NewSmartOTPPendingError`, `NewSmartOTPRejectedError`, `NewDuplicateRequestError`, `NewValidationError`, `NewWebSocketError`, `NewTradingWSError`. `LookupServerErrorCode(code int) (ServerErrorCode, bool)`.

`transport` (low level; the facades build these for you): `NewRestClient(cfg) *RestClient` with `Do(ctx, Request)`, `Request(method, path, params, jsonBody, content, headers)`, `Get`, `Post`, `Put`, `Delete`, `RateLimit() RateLimitInfo`, `SetAuthHeader`, `ClearAuthHeader`, `Config()`, `PrivateKey()`, `Close()`; `Request{Method, Path, Params, Query, JSON, Content, Headers, Retry *bool}` (`Retry` nil = GET only); `NewWebSocketClient(cfg, opts ...WSOption)` with `Connect()`, `ConnectContext(ctx)`, `Disconnect()`, `Send(map[string]interface{}) error`, `On(channel, handler)`, `Off(channel, handler)`, `SetToken`, `SetOnState`, `SetOnClose`, `LastCloseInfo`, `LastError`, `IsConnected`, `ReconnectCount`, `Wait`; options `WithAutoReconnect(bool)`, `WithTokenProvider(TokenProvider)`, `WithExpiryProvider(func() float64)`. Types `CloseInfo`, `ConnectionEvent`, `MessageHandler`, `RateLimitInfo`, `RejectionKind` (`RejectionAuth`, `RejectionRateLimited`, `RejectionTransient`), `SubscriptionBook` (`Record(request)`, `Requests()`, `Clear()`), `TokenProvider func(forceRefresh bool) (string, error)`, `WSOption`. Functions: `NewCloseInfo`, `CloseInfoFromError`, `AckErrorCategory`, `BackoffDelayMs`, `DecodeMessage`, `IsAck`, `MsUntilRefresh`, `RateLimitWaitMs`, `RoutesOf`, `SplitRequest`, `SplitSubscriptions`, `ClassifyRejection`, `NewSubscriptionBook`. Constants: `CloseMaxReasonRunes` (120), `CloseMaxReasonBytes` (123), `CloseAbnormalClosure` (1006), `HeaderAcceptLanguage`, and header names re-exported from the root package.

---

## 5. Models and fields

Conventions: market data models have `json` tags (wire names in parentheses where they differ from the field name); `account.Account` and `auth` models too. Portfolio, trading and stream models are built from maps by the `XxxFromMap` parsers and have **no** `json` tags. `...Raw` fields have tag `json:"-"` (not marshalled). Every `float64` price or value is approximate; where a `...Raw` string exists it holds the exact text the server sent (`""` when missing or null): parse it with a decimal library when exact decimals matter.

### 5.1 Auth (`auth`)

- `Token`: `AccessToken string` (`accessToken`), `TokenType string` (`tokenType`), `ExpiresAt int64` (`expiresAt`, epoch seconds; 0 = unknown = expired), `RefreshToken string` (`refreshToken`), `RefreshTokenExpiresAt int64` (`refreshExpiresAt`, epoch seconds). `String()` / `GoString()` never print the tokens.
- `OTPResponse`: `Message string`, `TransactionID string` (Smart OTP only). `String()` / `GoString()` hide it.
- `TokenRequest`: `APIKey` (`apiKey`), `APISecret` (`apiSecret`), `OTP` (`otp,omitempty`), `TransactionID` (`transactionId,omitempty`). `OTPRequest`: `APIKey`, `APISecret`. `RefreshTokenRequest`: `RefreshToken` (`refreshToken`). All hide secrets in `String()` / `GoString()`.
- `EnsureOptions`: `OTP string`, `TransactionID string`, `PollIntervalMs *int`, `PollMaxRetries *int`.

### 5.2 Market data (`market`)

- `OHLCData`: `Symbol string`, `TradingDate string` (format varies by endpoint), `OpenPrice` (`open`), `HighPrice` (`high`), `LowPrice` (`low`), `ClosePrice` (`close`), `Value` (`value`) all `float64`, `Volume int` (`volume`; the server sends a decimal, the fraction is cut toward zero). Raw: `OpenPriceRaw`, `HighPriceRaw`, `LowPriceRaw`, `ClosePriceRaw`, `ValueRaw`, `VolumeRaw` (exact volume).
- `MarketIndexSummary`: `TradingDate string`, `TotalTrade int`, `TotalTradeValue float64`, `TotalMatch int`, `TotalMatchValue float64`, `TotalDeal int`, `TotalDealValue float64`, `IndexChange float64`, `IndexChangePercent float64` (`indexChangePercentage`), `IndexValue float64`, `TotalAdvanceStock int`, `TotalDeclineStock int`, `TotalSteadyStock int` (`totalNoChangeStock`), `TotalCeilingStock int`, `TotalFloorStock int`, `TotalPropBuy int`, `TotalPropBuyValue float64`, `TotalPropSell int`, `TotalPropSellValue float64`; `*float64` (nil when omitted): `TotalBuyForeign`, `TotalBuyForeignValue`, `TotalSellForeign`, `TotalSellForeignValue`, `NetPurchasesForeignVolume`, `NetPurchasesForeignValue`. Raw (14): `TotalTradeValueRaw`, `TotalMatchValueRaw`, `TotalDealValueRaw`, `IndexChangeRaw`, `IndexChangePercentRaw`, `IndexValueRaw`, `TotalPropBuyValueRaw`, `TotalPropSellValueRaw`, `TotalBuyForeignRaw`, `TotalBuyForeignValueRaw`, `TotalSellForeignRaw`, `TotalSellForeignValueRaw`, `NetPurchasesForeignVolumeRaw`, `NetPurchasesForeignValueRaw`.
- `MarketIndexes`: `Index`, `IndexName string`, `Board *Board` (raw string kept for an unknown board), `BoardRaw *string` (`json:"-"`, exactly as sent).
- `SecuritiesInfo`: `Symbol string`, `Board *Board`, `Index string` (**Deprecated**: never sent, always `""`), `SymbolNameVi`, `SymbolNameEn string`, `LotSize *int`, `MaturityDate`, `FirstTradingDate`, `LastTradingDate`, `CWUnderlyingSymbol *string`, `CWExercisePrice`, `CWExecutionRatio *float64`, `ListedShares *int` (`listedShare`), `ICBCode`, `ICBName *string`, `IIndex` (`iIndex`), `INAV` (`iNav`), `OpenInterest`, `SettlementPrice *float64`, `StockType *string`. An omitted or empty field is nil. Raw (6): `CWExercisePriceRaw`, `CWExecutionRatioRaw`, `IIndexRaw`, `INAVRaw`, `OpenInterestRaw`, `SettlementPriceRaw`.
- `SecuritiesSummary`: `Symbol`, `TradingDate string`; `float64`: `PriceChange`, `PriceChangePercent` (`priceChangePercentage`), `OpenPrice` (`open`), `HighPrice` (`high`), `LowPrice` (`low`), `ClosePrice` (`close`), `AveragePrice` (`average`), `TotalMatchValue`, `TotalTradeBuy`, `TotalTradeSell`, `TotalForeignBuyValue`, `TotalForeignSellValue`, `TotalDealValue`, `OpenInterest`, `SettlementPrice`; `int`: `TotalMatch`, `TotalBuy`, `TotalSell`, `TotalForeignBuy`, `TotalForeignSell`, `RemainForeignRoom`, `TotalForeignRoom`, `TotalDeal`; `Ceiling`, `Floor`, `RefPrice *float64` (**Deprecated**: never sent, always nil; use `GetMasterData`). Raw (15): `PriceChangeRaw`, `PriceChangePercentRaw`, `OpenPriceRaw`, `HighPriceRaw`, `LowPriceRaw`, `ClosePriceRaw`, `AveragePriceRaw`, `TotalMatchValueRaw`, `TotalTradeBuyRaw`, `TotalTradeSellRaw`, `TotalForeignBuyValueRaw`, `TotalForeignSellValueRaw`, `TotalDealValueRaw`, `OpenInterestRaw`, `SettlementPriceRaw`.
- `MasterData`: `Board Board`, `Symbol`, `TradingDate string`, `Ceiling`, `Floor`, `RefPrice float64` (no Raw).
- `CorporateAction`: `Symbol`, `EventTitle`, `ExrightDate`, `RecordDate`, `IssueDate`, `Exchange`, `Ratio`, all `string` as sent (dates stay `yyyy/MM/dd` text, `Ratio` is not parsed; blank, null or missing = `""`).
- `OHLCFile` (result of the `DownloadOHLC...` functions): `Path string` (absolute, inside `destDir`), `Symbol string`, `Timeframe Timeframe` (`1m`, `15m` or `1d`), `PeriodStart`, `PeriodEnd` (`*time.Time`, first and last day the file covers, UTC midnight, date only; both `nil` for `1d`), `SizeBytes int64`, `AlreadyExisted bool` (true: the file was already there and overwrite was off, nothing downloaded). No link, token or header.
- `OHLCQuery`: see 4.3. **Deprecated**: `DownloadData{Data, TotalCount}`, `DownloadDataRequest{Symbol, Timeframe}`.

### 5.3 Account and portfolio

- `account.Account`: `AccountNo string` (`accountNo`), `AccountType *AccountType` (`accountType`; known value, the raw string for an unknown one such as `"2"`, nil when missing).
- `portfolio.EquityAccountBalance`: `AccountNo string`; `float64`: `AccountBalance`, `TotalDebt`, `InterestLoan`, `OverdueFeeLoan`, `Withdrawable`, `OnHoldCash`, `SellUnmatched`, `SellT0`, `SellT1`, `SellT2`, `BuyUnmatched`, `BuyT0`, `BuyT1`, `BuyT2`, `AdvanceCashT0`, `AdvanceCashT1`, `HoldSubscription`, `Dividend`; flags `HasInterestLoan`, `HasOverdueFeeLoan`, `HasAdvanceCashT0`, `HasAdvanceCashT1`, `HasDividend bool`. For equity accounts the server currently sends those five values as null, which read as 0; a flag is true only when that response carried a number. Check the flag before treating 0 as a real value.
- `portfolio.DerivativeAccountBalance`: `AccountNo string`; `float64`: `AccountBalance`, `Fee`, `Commission`, `Interest`, `ExtInterest`, `Loan`, `DeliveryAmount`, `FloatingPL`, `TradingPL`, `TotalPL`, `Withdrawable`, `CashSSI`, `ValidNonCashSSI`, `WithdrawableSSI`, `CashVSDC`, `ValidNonCashVSDC`, `WithdrawableVSDC`. **Deprecated** methods `CashWithdrawableSSI()` / `CashWithdrawableVSDC()` (use the fields).
- `portfolio.EquityPosition`: `AccountNo`, `Symbol string`; `int`: `Quantity`, `BlockQuantity`, `DividendQuantity`, `BuyingQuantity`, `BoughtQuantity`, `SellingQuantity`, `SoldQuantity`, `T1SellQuantity`, `T2SellQuantity`, `T1BuyQuantity`, `T2BuyQuantity`, `MortgageQuantity`, `SellableQuantity`, `RestrictedQuantity`; `CostPrice float64`.
- `portfolio.DerivativePosition`: `AccountNo`, `Symbol string`, `Long`, `Short`, `Net int`, `BidAvgPrice`, `AskAvgPrice`, `TradePrice`, `FloatingPL`, `TradingPL float64`. `AllDerivativePosition`: `OpenPositions`, `ClosedPositions []DerivativePosition`, `AccountNo string`.
- `portfolio.EquityPPMMR`: `AccountNo string` and `float64` fields `Dividend`, `LoanValue`, `TotalDebt`, `Debt`, `Liability`, `LiabilitySSI`, `NetLiability`, `Fees`, `InterestSSI`, `InterestSPV`, `Withdrawable`, `EE`, `EE50`, `EE60`, `EE70`, `EE80`, `EE90`, `Action`, `ActionSSI`, `Equity`, `EquitySSI`, `EECash`, `HoldSubscription`, `BankBalance`, `OnHoldCash`, `Doverdue`, `DoverdueSSI`, `AccountBalance`, `D`, `DSPV`, `DSSI`, `CIA`, `CollateralAsset`, `CollateralAssetSSI`, `TotalAssets`, `TotalEquity`, `TotalEquitySSI`, `LMV`, `LMVMargin`, `LMVMarginSSI`, `CallLMV`, `ForceLMV`, `CallLMVSSI`, `ForceLMVSSI`, `LMVNonMarginable`, `LMVNonMarginableSSI`, `PreLoan`, `MarginRatio`, `MarginRatioSSI`, `PurchasingPower`, `EEOrigin`, `BuyUnmatched`, `SellUnmatched`, `BuyT0`, `SellT0`, `SellT1`, `SellT2`, `BuyT1`, `BuyT2`, `CreditLimit`, `MarginCallLMVSold`, `MarginCallLMVSoldSSI`, `MarginCall`, `MarginCallSSI`, `CollateralA`, `CollateralNon`, `CollateralASSI`, `CollateralNonSSI`, `CallMargin`, `CallForceSell`, `CallMarginSSI`, `CallForceSellSSI`, `AR`. The parser reads the server key first and an alternative casing second.
- `portfolio.DerivativePPMMR`: `AccountNo string` and `float64` fields `AccountBalance`, `Fee`, `Commission`, `Interest`, `Loan`, `DeliveryAmount`, `FloatingPL`, `TradingPL`, `TotalPL`, `Marginable`, `Depositable`, `RCCall`, `Withdrawable`, `NonCashDrawableRCCall`, `CashSSI`, `ValidNonCashSSI`, `TotalAssetSSI`, `WithdrawableSSI`, `EESSI`, `CashVSDC`, `ValidNonCashVSDC`, `TotalAssetVSDC`, `WithdrawableVSDC`, `EEVSDC`, `SpreadMarginSSI`, `DeliveryMarginSSI`, `MarginReqSSI`, `AccountRatioSSI`, `UsedLimitWarningLevel1SSI`, `UsedLimitWarningLevel2SSI`, `UsedLimitWarningLevel3SSI`, `MarginCallSSI`, `SpreadMarginVSDC`, `DeliveryMarginVSDC`, `MarginReqVSDC`, `AccountRatioVSDC`, `UsedLimitWarningLevel1VSDC`, `UsedLimitWarningLevel2VSDC`, `UsedLimitWarningLevel3VSDC`, `MarginCallVSDC`, `TotalEquity`, `ExtInterest`.
- `portfolio.Order`: `AccountNo`, `ClientRequestID`, `OrderID`, `Symbol string` (from `symbol`, fallback `instrumentId`), `Side trading.OrderSide`, `OrderType trading.OrderType`, `Price float64` (0 for a market-priced order) and `PriceText string` (the word `ATO`, `ATC`, `MP`, ...), `AvgPrice float64`, `Quantity int`, `OSQuantity *int` (the REST order book never sends it: nil), `FilledQuantity`, `CancelQuantity int`, `Status trading.OrderStatus`, `InputTime`, `ModifyTime string` (`yyyy/MM/dd HH:mm:ss`), `Message string` (reason of a rejection). Unknown side, type or status values are kept as the raw string.
- Containers: `AccountBalance{Equity, Derivative}`, `Position{Equity, Derivative}`, `PPMMR{Equity, Derivative}` (a section the account does not have is nil); `OrderBook{Orders []Order, TotalOrders int}` (`TotalOrders` is informational: page until a page is empty). Requests: `AccountBalanceRequest{ClientID, AccountNo}`, `PositionsRequest{ClientID, AccountNo, QuerySummary}`, `PPMMRRequest{AccountNo}`, `OrderBookRequest{AccountNo, FromDate, ToDate, Page, Size, Symbol, OrderStatus}`.

### 5.4 Orders and FCO (`trading`)

- `PlaceOrderResponse`: `OrderID`, `ClientRequestID string`, `Status OrderStatus`. `ModifyOrderResponse`: `ClientModifyID`, `OrderID`, `ClientRequestID`, `Status`. `CancelOrderResponse`: `ClientCancelID`, `OrderID`, `ClientRequestID`, `Status`.
- `BatchPlaceOrderItem`: `AccountNo`, `Symbol string`, `Side OrderSide`, `Quantity int`, `Price float64`, `OrderType OrderType`, `ClientRequestID string` (generated when empty). `BatchCancelOrderItem`: `AccountNo`, `OrderID`, `ClientRequestID`. `BatchOrderResponse`: `BatchRequestID string`, `Results []BatchOrderResult` (request order). `BatchOrderResult`: `ClientRequestID`, `OrderID string`, `Status OrderStatus`, `Success bool`, `ErrorCode`, `ErrorMessage`, `ClientCancelID string`. REST parses `Success` leniently; the trading WebSocket typed batch accepts only the JSON boolean `true`.
- `MaxBuySellResponse`: `AccountNo`, `Symbol string`, `MaxBuyQuantity`, `MaxSellQuantity int`, `MarginRatio *string`, `PurchasingPower *int` (both nil on derivative accounts, which is not 0). **Deprecated** method `PurchasePower() string`.
- `FCOInfo`: `FCOID`, `ClientID string` (the server's `username`: hidden from `String()` / `GoString()` / `%v` / `%+v` / `%#v`, still in `json.Marshal`), `AccountNo string`, `Quantity int`, `Price string`, `PriceSlip *float64`, `Symbol string`, `Type FCOType`, `FromDate`, `ToDate string`, `MatchedQuantity int`, `IsPlaceOrder bool`, `Status FCOStatus`, `Detail string`, `Params *FCOParams`, `OrderType OrderType`.
- `FCOParams`: `StopPrice`, `ActivePrice`, `TrailingAmount`, `TPActivePrice`, `SLActivePrice *float64`, `Side OrderSide`, `TPPrice`, `SLPrice string`, `TPSlip`, `SLSlip *float64`, `Operator FCOOperator` (name or number 0..4, read with `ParseFCOOperator`).
- `FCOListResponse` / `FCOOrderBookResponse`: `PageIndex`, `PageSize`, `ItemsCount`, `PagesCount int`, and `FCOList []*FCOInfo` / `OrderBook []*FCOOrder`.
- `FCOOrder`: `FCOID`, `AccountNo string`, `Quantity int`, `Price`, `Symbol string`, `Side OrderSide`, `OrderType OrderType`, `IsMainOrder`, `IsAttachedOrder bool`, `CreatedTime`, `UpdatedTime`, `UniqueID`, `OrderID string`, `MatchedQuantity`, `OSQuantity int`, `AvgPrice float64`, `Status OrderStatus`, `Detail string`, `Type FCOType`.
- `FCOStatusHistoryItem`: `State`, `Time string`, `Code *string`, `Detail string`. `FCOPlaceResponse`: `FCOID`. `FCOCancelResponse`: `FCOID`, `Username string` (hidden from `String()` / `GoString()`). `FCOCommon`: `FCOID`, `AccountNo`, `Symbol`, `Quantity`, `MatchedQuantity`, `IsPlaceOrder`, `Type`.
- `FCOListRequest`: `AccountNo`, `FCOID string`, `Type FCOType`, `ProcessStatus []FCOStatus`, `Symbol string`, `Side OrderSide`, `FromDate`, `ToDate string` (dates only), `PageIndex`, `PageSize int`. `FCOOrderBookRequest`: `FCOID`, `PageIndex`, `PageSize`. `MaxBuySellRequest`: `AccountNo`, `Symbol`, `Price *float64`.
- FCO params: `GTDParams{AccountNo, Symbol, Side, Price interface{}, PriceSlip float64, Quantity int, FromDate, ToDate, DeviceID, UserAgent, Code string}`; `StopParams{AccountNo, Symbol, Side, StopPrice float64, Operator FCOOperator, Quantity, FromDate, ToDate, Price interface{}, PriceSlip, FCOType (default stop), DeviceID, UserAgent, Code}`; `TrailingStopParams{AccountNo, Symbol, Side, Quantity, ActivePrice, TrailingAmount, PriceSlip, FromDate, ToDate, FCOType (default trailing_stop), DeviceID, UserAgent, Code}`; `OCOParams{AccountNo, Symbol, Quantity, Side, TPActivePrice, SLActivePrice float64, TPPrice, SLPrice interface{}, TPSlip, SLSlip float64, FromDate, ToDate, FCOType, DeviceID, UserAgent, Code}`; `BullBearParams` = the `OCOParams` fields plus `Price interface{}` and `PriceSlip float64`. `DeviceID` and `UserAgent` are filled by the SDK; `Code` is the OTP (omitted when empty).
- Request payloads (`ToJSON`): `PlaceOrderRequest{AccountNo, Symbol, Side, Quantity, Price, OrderType, ClientRequestID, DeviceID, UserAgent}`, `ModifyOrderRequest{AccountNo, Quantity *int, Price *float64, OrderID, ClientModifyID, ClientRequestID, DeviceID, UserAgent}`, `CancelOrderRequest{AccountNo, OrderID, ClientRequestID, ClientCancelID, DeviceID, UserAgent}`, `FCOCancelRequest{FCOID, DeviceID, UserAgent, Code}`, `BatchOrderRequest{BatchRequestID string, BatchRequestTime int64, Orders []interface{}}`.

### 5.5 Stream messages (`stream`)

- `TradeMessage`: `Type DataType`, `TradingTime`, `Symbol string`, `Price float64`, `Quantity int`, `Side string`, `TotalVolume int`, `Open`, `High`, `Low`, `Avg *float64` (nil when omitted).
- `QuoteMessage`: `Type`, `TradingTime`, `Symbol`, `BidPrices []float64`, `BidVolumes []int`, `AskPrices []float64`, `AskVolumes []int` (parallel slices).
- `IntervalMessage` (candle): `Type` (always `DataTypeTrade`, also for index candles: use the topic), `IntervalTime`, `TradingTime`, `Symbol string`, `Open`, `High`, `Low`, `Close float64`, `Volume int`.
- `IndexTickMessage` (`trade.index.<code>`): `Type`, `Symbol`, `Board`, `Status`, `TradingTime string`; `*float64`: `Value`, `Change`, `ChangePercent`, `Advances`, `Declines`, `NoChange`, `Ceilings`, `Floors`, `TotalMatchValue`, `TotalMatchQuantity`, `TotalPutValue`, `TotalPutQuantity`, `TotalQuantity`, `TotalValue`; `Raw map[string]interface{}` (field meanings were inferred from the server's abbreviations).
- `IndexSummaryMessage`: `Index string`, `Data map[string]interface{}` (untouched); `Get(keys ...string) interface{}`.
- `ForeignRoomMessage`: `Type`, `TradingTime`, `Symbol`, `TotalRoom`, `CurrentRoom`, `BuyQuantity`, `BuyValue`, `SellQuantity`, `SellValue int`.
- `OddLotMessage`: `Type`, `TradingTime`, `Symbol`, `Price float64`, `Quantity int`, `BidPrices`, `BidVolumes`, `AskPrices`, `AskVolumes`. `PutMessage`: `Type`, `TradingTime`, `Symbol`, `Price float64`, `Quantity`, `TotalQuantity`, `TotalValue int`.
- `MarketDataMessage` (`market.<symbol>`): `Symbol`, `Board`, `TradingTime string`, `Ceiling`, `Floor`, `RefPrice *float64`. `MarketFlagMessage`: `Board` (`HOSE`, `HNX`, `UPCOM` or `DER`), `TradingTime`, `Flag string`. `MarketStatusMessage`: `Market`, `Status`, `TradingDate string`. `HeartbeatMessage`: `Method StreamingMethod`, `Channel StreamingChannel`, `Status`, `Message string`.
- `OrderStatusMessage`: `Type StreamingType`, `AccountNo`, `ClientRequestID`, `OrderID`, `Symbol string`, `Side OrderSide`, `OrderType OrderType`, `Price float64`, `PriceText string`, `Quantity`, `OSQuantity`, `FilledQuantity`, `CancelQuantity int`, `Status OrderStatus`, `InputTime`, `ModifiedTime`, `Message string` (always the server's `rejectReason`), `AvgPrice float64`, `AvgPriceText`, `RejectReason`, `SystemRequestID`, `ErrorCode` (the server leaves it empty), `ErrorMessage`, `NotifyID`, `ConnectionID string`. Read `RejectReason` and `ErrorMessage` for a rejection.
- `OrderMatchMessage`: `Type`, `NotifyID`, `ConnectionID`, `ClientRequestID`, `OrderID`, `Symbol string`, `Side OrderSide`, `AccountNo string`, `MatchPrice float64`, `MatchPriceText string`, `MatchQty int`, `MatchTime string`.
- `PortfolioMessage` (derivative accounts only): `Type`, `AccountNo string`, `TotalAsset`, `CashBalance`, `StockValue *float64` (always nil: never sent), `Symbol string`, `LongQty`, `ShortQty`, `Net int`, `BidAvgPrice`, `AskAvgPrice`, `TradePrice`, `MarketPrice`, `FloatingPL`, `TradingPL *float64`, `PositionType`, `NotifyID`, `ConnectionID string`.
- `FCOOrderUpdateMessage`: `FCOID string`, `ProcessStatus FCOStatus`, `MatchedQuantity int`, `IsPlaceOrder bool`, `Symbol string`, `Quantity int`, `Price`, `AccountNo`, `UpdatedTime`, `Status`, `Message`, `Username`, `EventType string`, `Type FCOType` (the FCO order type). `Username` is hidden from `String()` / `GoString()`.
- `RequestMessage`: `Method StreamingMethod`, `Channel StreamingChannel`, `Topics []string`.

### 5.6 Trading WebSocket and connection types

- `tradingws.Response`: `ID`, `Method string`, `Status int`, `Result interface{}`, `RateLimit map[string]interface{}`, `ReceivedTime interface{}`, `ServerProcessingTime *float64` (ms; only on the direct reply to a command).
- `tradingws.OrderBookQuery`: `AccountNo`, `FromDate`, `ToDate string` (required), `Symbol string`, `OrderStatus trading.OrderStatus`, `PageIndex` (1-based), `PageSize int`.
- `tradingws.SubscribeAckResult`: `Method`, `Channel`, `Status` (`"ok"` on success), `Message` (built by the SDK, never server text; do not branch on it), `Subscribed int` (`AckCountUnknown` = -1 when unreadable), `Rejected []RejectedCategory{Category string, Count int}`, `Partial bool`, `Unparsed bool` (part of the text was dropped: treat the result as incomplete).
- `tradingws.TradingEvent`: `Channel`, `Topic string`, `Data interface{}`; `Kind() TradingEventKind`; `String()` / `GoString()` print only the kind (the topic holds an account number).
- `transport.CloseInfo`: `Code int`, `Reason string` (cleaned, at most 120 characters / 123 bytes); `IsNormal()` (1000/1001), `String()`. `transport.ConnectionEvent`: `State string`, `ReconnectCount int`, `Err error`. `transport.RateLimitInfo`: `Limit`, `Remaining *int`.

### 5.7 Hidden and sensitive fields

- Never printed by `String()` / `GoString()`: the values of `Config.APIKey`, `Config.APISecret`, `Config.PrivateKey`, `Config.Proxy` (each shown as `***` or `""` only); every token and secret in `auth.Token`, `TokenRequest`, `RefreshTokenRequest`, `OTPRequest`, `OTPResponse`; `trading.FCOInfo.ClientID`; `trading.FCOCancelResponse.Username`; `stream.FCOOrderUpdateMessage.Username`; `tradingws.TradingEvent.Topic` and `Data`.
- Still readable and still sensitive: those fields themselves, every `AccountNo`, `ClientRequestID`, `OrderID`, `FCOID`, `NotifyID`, and the raw maps (`IndexTickMessage.Raw`, `Response.Result`, `OnEvent` frames, raw maps from `SetOnData` / `SetOnTrading`). `AccountNo` IS printed by the `String()` of `FCOInfo` and `FCOOrderUpdateMessage`. Do not log whole models or raw frames.

---

## 6. Enums, constants, error codes

### 6.1 Enums (string-based types; an unknown server value is kept as its raw string, so always handle a default case)

- `trading.OrderSide`: `OrderSideBuy` `"B"`, `OrderSideSell` `"S"`. `OrderSideFromValue(raw) (OrderSide, bool)`.
- `trading.OrderType`: `OrderTypeATO`, `OrderTypeATC`, `OrderTypeLO`, `OrderTypeMTL` (HOSE market-to-limit), `OrderTypeMP` (HNX/UPCOM market price), `OrderTypeMOK`, `OrderTypeMAK` (HNX), `OrderTypePLO` (post-close limit). `OrderTypeFromValue`.
- `trading.OrderStatus`: `OrderStatusPending` `PD` (accepted, not yet at the exchange), `OrderStatusPendingApproval` `WA`, `OrderStatusReady` `RS`, `OrderStatusSent` `SD`, `OrderStatusQueued` `QU`, `OrderStatusFilled` `FF`, `OrderStatusPartialFilled` `PF`, `OrderStatusPartialCancelled` `FFPC`, `OrderStatusPendingModify` `WM`, `OrderStatusPendingCancel` `WC`, `OrderStatusCancelled` `CL`, `OrderStatusRejected` `RJ`, `OrderStatusExpired` `EX`, `OrderStatusPreSession` `IAV`, `OrderStatusSOI` `SOI`, `OrderStatusPAS` `PAS`, `OrderStatusCPL` `CPL`, `OrderStatusRequested` `RQ`, `OrderStatusError` `ERR`. `OrderStatusFromValue`.
- `trading.FCOType`: `FCOTypeGTD` `gtd`, `FCOTypeStop` `stop`, `FCOTypeStopLimit` `stop_limit`, `FCOTypeTrailingStop` `trailing_stop`, `FCOTypeTrailingStopLimit` `trailing_stop_limit`, `FCOTypeOCO` `oco`, `FCOTypeBullBear` `bullbear`. `FCOTypeFromValue`.
- `trading.FCOOperator` (response number in brackets): `FCOOperatorGreaterOrEqual` `greater_or_equal` (0), `FCOOperatorEqual` `equal` (1), `FCOOperatorGreater` `greater` (2), `FCOOperatorLesser` `lesser` (3), `FCOOperatorLesserOrEqual` `lesser_or_equal` (4). `FCOOperatorFromValue`, `ParseFCOOperator(raw) FCOOperator`.
- `trading.FCOStatus`: `FCOStatusInit` `INIT`, `FCOStatusWait` `WAIT`, `FCOStatusTri` `TRI`, `FCOStatusTrit` `TRIT`, `FCOStatusTer` `TER`, `FCOStatusFis` `FIS`, `FCOStatusWc` `WC`, `FCOStatusExp` `EXP`, `FCOStatusErr` `ERR`. `FCOStatusFromValue`.
- `market.Board`: `BoardHOSE`, `BoardHNX`, `BoardUPCOM`, `BoardDerivatives` (`DERIVATIVES`: stream and master data only, not the REST data endpoints). `BoardFromValue`.
- `market.Timeframe`: `TimeframeMinute1` `1m`, `TimeframeMinute3` `3m`, `TimeframeMinute5` `5m`, `TimeframeMinute15` `15m`, `TimeframeHour1` `1h`, `TimeframeDay1` `1d`; `TimeframeWeek1` `1w` and `TimeframeMonth1` `1M` exist but the server rejects them (400210).
- `account.AccountType`: `AccountTypeEquity` `Cash`, `AccountTypeEquityMargin` `Margin`, `AccountTypeDerivative` `Derivative`. `AccountTypeFromValue`.
- `stream`: intervals `IntervalTick` `tick`, `IntervalMinute1` `1m`, `IntervalMinute5` `5m`, `StreamIntervalAll` `*` (type `market.Timeframe`); `DataType` (`DataTypeQuote`, `DataTypeTrade`, `DataTypeOddLot`, `DataTypeMarket`, `DataTypeRoom`, `DataTypePut`, `DataTypeIndexSummary`); `DataTopic` (`DataTopicQuote` `quote.`, `DataTopicTrade` `trade.`, `DataTopicOddLot`, `DataTopicMarket`, `DataTopicRoom`, `DataTopicPut`, `DataTopicIndexSummary`); `StreamingChannel` (`StreamingChannelData` `DATA`, `StreamingChannelHeartbeat` `HEARTBEAT`, `StreamingChannelTrading` `TRADING`); `StreamingMethod` (`StreamingMethodSubscribe`, `StreamingMethodUnsubscribe`, `StreamingMethodPingPong`, `StreamingMethodListSubscription`); `StreamingType` (`StreamingTypeOrder` `orderEvent`, `StreamingTypeOrderMatch` `orderMatchEvent`, `StreamingTypePortfolio` `clientPortfolioEvent`, `StreamingTypeFCOOrder` `fcoEvent`); `TopicMarketFlag` `market.flag`.
- `tradingws`: `SignatureEncoding` (`EncodingAuto`, `EncodingHex`, `EncodingBase64`); `TradingEventKind` (`TradingEventKindOrder`, `TradingEventKindPortfolio`, `TradingEventKindUnknown`); reject categories `RejectInvalid` `Invalid`, `RejectDeniedScope` `Denied (scope)`, `RejectDeniedAccount` `Denied (account)`, `RejectLimitReached` `Rejected (subscription limit reached)`; `AckCountUnknown` = -1.

### 6.2 Error types (root package)

All embed `SSIError{Message, Code string; StatusCode int; ResponseBody map[string]interface{}; Headers map[string]string}` and implement `Unwrap()` to their parent, so `errors.As` works at any level. SDK error text never contains the response body, URL, token, account number or signed params; still, log `Code`, `StatusCode` and the type, not `ResponseBody`.

| Type | Embeds | When |
|------|--------|------|
| `ValidationError` | `SSIError` | Local input check failed; nothing was sent. |
| `APIError` | `SSIError` | Other API errors (4xx/5xx), and market data list bodies with a `code` other than 200/204. |
| `DuplicateRequestError` | `APIError` | HTTP 409: `clientRequestId` / `batchRequestId` already used today. The first order may be live: never resend under a new id. |
| `AuthenticationError` | `SSIError` | 401: bad credentials or token. |
| `ForbiddenError` | `AuthenticationError` | 403 on REST or the stream (3.3). |
| `SmartOTPPendingError` | `AuthenticationError` | 202 / 401114: poll again with the same transaction id. |
| `SmartOTPRejectedError` | `AuthenticationError` | 401113 / 401115 / 401116: terminal. |
| `ReauthenticationRequiredError` | `AuthenticationError` | Session cannot be refreshed; token cleared; new OTP needed. |
| `RateLimitError` | `SSIError` | 429. `RetryAfterMs *int` (from `Retry-After` seconds), `Limit *int`, `Remaining *int`, `Reset *float64` (server unit, normally nil). |
| `WebSocketError` | `SSIError` | WebSocket failures: not connected, send failure, timeout waiting for a reply, socket closed while waiting (message includes `code N, reason "..."` when known). |
| `TradingWSError` | `WebSocketError` | Error frame or refusal from the trading WebSocket: `Status int`, `ErrorCode string`, `ServerMessage string`. Never carries the signed params. |

Also `market.ErrNotImplemented` (a plain `error`; compare with `errors.Is`). **Deprecated**: no function returns it any more (it was the result of the removed `DownloadOHLC1Minute` / `DownloadOHLC1Day`). It stays only so old code compiles.

### 6.3 `ServerErrorCode` (`fc.ServerErrorCode`, an `int` type)

`IsKnown() bool` and `LookupServerErrorCode(code int) (ServerErrorCode, bool)` know 35 numbers; an unknown code never errors. Knowing a code does not change how the SDK maps or retries an error. Four pairs share one number and cannot be told apart: 400104, 401105, 401114, 401013. The signature codes (4010xx) do not line up with the server's own mapping file: trust the number. `SSIError.Code` is a `string`: convert it with `strconv.Atoi` before comparing.

| Constant(s) | Code | Meaning (from the SDK comments) |
|-------------|------|---------------------------------|
| `ErrCredentialNotLinkedToClient` | 400101 | Credential not linked to the client |
| `ErrTwoFAInfoError`, `ErrTwoFAInfoMissing` | 400102, 400103 | 2FA info error / missing |
| `ErrOTPSendFailed` = `ErrSymbolRequired` | 400104 | OTP could not be sent / symbol is required |
| `ErrPushApprovalCreateFailed` | 400171 | Smart OTP push could not be created |
| `ErrOTPVerificationFailed` | 401100 | OTP verification failed |
| `ErrRefreshTokenInvalid`, `ErrRefreshClientMissing`, `ErrRefreshTokenRevokedOrExpired`, `ErrRefreshAPIKeyGone` | 401101-401104 | Refresh unusable: new OTP needed |
| `ErrInvalidAPICredential` = `ErrTokenWithoutOTP` | 401105 | Invalid API credential / token without OTP |
| `ErrRefreshTokenWrongType`, `ErrRefreshTokenMissingJTI`, `ErrRefreshTokenMissingKeyID` | 401106-401108 | Named after the server `msg`, meaning not confirmed; also refresh failures that need a new OTP |
| `ErrPushApprovalNotFound` | 401113 | Smart OTP terminal |
| `ErrPushApprovalPending` = `ErrSmartOTPPending` | 401114 | Smart OTP pending |
| `ErrPushApprovalRejected`, `ErrPushApprovalForeignTransaction` | 401115, 401116 | Smart OTP terminal |
| `ErrNoScopeGranted` | 403100 | Token lacks the scope |
| `ErrSignatureMissing`, `ErrSignatureBodyEmpty` | 401006, 401008 | Signature refused |
| `ErrSignatureMismatch` = `ErrSignatureInvalid` | 401013 | Signature refused |
| `ErrModifyPriceAndQuantity` | 400107 | A modify changed both price and quantity |
| `ErrReplayWindowExceeded` | 400111 | Request time outside the replay window |
| `ErrSymbolInvalidCharacters` | 400006 | Symbol has invalid characters |
| `ErrFromAfterTo` | 400202 | `from` after `to` |
| `ErrBoardNotAllowed` | 400208 | Board not allowed |
| `ErrTimeframeNotSupported` | 400210 | Timeframe not supported (`1w`, `1M`) |
| `ErrDateFormatInvalid` | 400213 | Date format invalid |
| `ErrIndexSummaryNeedsOneOf`, `ErrSecuritiesInfoNeedsOneOf`, `ErrSecuritiesSummaryNeedsSymbolXorIndex` | 504207, 504208, 504209 | Missing or conflicting query parameters |
| `ErrRequestCancelled` | 499 | Named after the server `msg`; not confirmed |
| `ErrTokenClientIDMismatch`, `ErrTokenScopesClaimMissing` | 500100, 500101 | Named after the server `msg`; may mean something else on the Data and Trading APIs: branch on the code AND the API |

### 6.4 Public constants (root package; `...Ms` values are milliseconds)

`Version` `"3.4.2"`; `DefaultAPIURL`, `DefaultStreamingURL`, `DefaultTradingAPIDomain`, `DefaultTradingWSDomain`, `TradingWSPath` (`/ws/v3/trading`); `DefaultTimeoutMs` 60000, `DefaultMaxRetries` 5, `DefaultRetryDelayMs` 2000, `DefaultRateLimitPerSecond` 10, `DefaultMaxGetRetries` 3, `MaxAllowedGetRetries` 10, `DefaultOTPPollIntervalMs` 5000, `DefaultOTPPollMaxWaitMs` 60000, `MaxBatchOrders` 20, `MaxClientRequestIDLength` 20, `MaxAcceptLanguageLength` 35, `MaxDownloadHosts` 16, `DefaultSize` 1000, `DefaultPage` 1, `HTTPStatusConflict` 409, `TokenExpirySkewMs` 30000, `SmartOTPPendingStatus` 202, `SmartOTPPendingCode` 401114, `RateLimitMaxRetries` 3, `RateLimitDefaultWaitMs` 1000, `RateLimitMaxWaitMs` 30000, `WSReconnectMaxDelayMs` 60000, `WSRateLimitBackoffMs` 30000, `WSRateLimitMaxWaitMs` 180000, `WSTokenRefreshLeadMs` 60000, `WSTokenRefreshMaxWaitMs` 86400000, `WSTokenRefreshMinIntervalMs` 30000, `WSServerMaxConnections` 10, `WSMaxFrameBytes` 4000, `TopicMarketFlag`; `DateLayout`, `DateTimeLayout`; `DefaultUserAgent`; header names `HeaderContentType`, `HeaderAccept`, `HeaderAuthorization`, `HeaderRetryAfter`, `HeaderRateLimitLimit`, `HeaderRateLimitRemaining`, `HeaderSignature`, `HeaderUserAgent`, `ContentTypeJSON`, `AuthSchemeBearer`; routes `WSRouteAck`, `WSRouteError`, `WSRouteListSubscription`, `WSRouteID`. Variables: `RefreshReauthCodes`, `SmartOTPTerminalCodes`, `TradingAPIPathPrefixes`.

---

## 7. Streaming and Trading WebSocket behaviour

### 7.1 Close information (both sockets)

- `SetOnClose(func(transport.CloseInfo))` (on `stream.Service`, `tradingws.Client`, `tradingws.Service`) is called once each time the **server** ends the connection: a close frame, or a drop without one (`Code` 1006 `transport.CloseAbnormalClosure`, empty `Reason`). A close frame without a status gives `Code` 1005. Do not compare these numbers with other SDKs.
- Not called for a close you start (`Disconnect`, `Close`, the SDK's own token-refresh reconnect, a close frame the server echoes back), nor when the server refuses at the handshake (HTTP 403, or a `{"code":403}` frame followed by close 1008): you get the error instead (`*fc.ForbiddenError`, `*fc.AuthenticationError` or `*fc.TradingWSError`).
- `Reason` is informational server text, cleaned and cut. **Do not branch on `Reason`**; use `Code` (`IsNormal()` for 1000/1001).
- `LastCloseInfo()` returns a copy, is `nil` before the first close and after each new `Connect`, and survives an automatic reconnect.
- The callback runs on an SDK goroutine with no lock held: keep it short and do not call `Disconnect` from it. A panic in it is recovered.

### 7.2 Stream (`ssi.Stream` / `stream.Service`)

- **Channels:** `DATA` for market topics, `TRADING` for `order.*` / `portfolio.*`, `HEARTBEAT`.
- **Topics:** `trade.<f>`, `quote.<f>`, `room.<f>`, `oddlot.<f>`, `put.<f>`, `market.<f>`, `indexsummary.<f>`, `trade.index.<f>`, `market.flag`, `order.<account>`, `portfolio.<account>`. Build them with `stream.BuildTopic` or the `Subscribe*` methods (invalid input: `*fc.ValidationError`, nothing sent).
- **Filter rules:** `*`, one code (`VNM`, `HOSE`), or a **list of codes joined with `-`** (`trade.ACB-SSI-HPG@tick` = ACB, SSI and HPG; not a range). A list holds up to 100 distinct codes (case-insensitive), each 1-64 letters, digits or `_`; every code counts toward the server's per-connection subscription cap (100 in the server code; deployed value not confirmed). A comma list is refused. Codes are upper-cased (not account keys); `UPCOMINDEX` becomes `HNXUPCOMINDEX`. For `order` / `portfolio` the filter is `*` or ONE account key (letters, digits, `_`, `-`) and is never split.
- **Intervals:** `tick`, `1m`, `5m` (only on `trade` and `trade.index`; a `trade.index` candle needs concrete codes). `@*` (`StreamIntervalAll`) is the basket/exchange fan-out (`trade.VN30@*`, `quote.HOSE@*`), valid for `trade`, `quote`, `room`, `put`, `oddlot` with ONE concrete index or exchange code, never with a list. A bare `trade.VN30` is an exact key and never matches a tick: use `@tick` for a symbol, `@*` for a basket or exchange.
- **Subscribe:** fire-and-forget; the ack goes to `onResponse`. When the server answers `ok` but refused part of it, the SDK logs one line with category and count only. Requests above about 4000 bytes (`fc.WSMaxFrameBytes`) are split as a precaution.
- **First connect:** up to `Config.MaxRetries` attempts (at least 1) with backoff, then `Connect` returns `*fc.WebSocketError`.
- **Reconnect (`Config.AutoReconnect`, default true):** after a server close or drop the supervisor waits an exponential backoff from `RetryDelayMs` with jitter (50 ms to 60 s; the attempt count resets when the connection lasted more than 10 s), always closes the old socket first (the server allows 10 sockets per client, `fc.WSServerMaxConnections`), opens a new one with a fresh token, re-sends only what is still subscribed (at most 100 topics; one INFO line starting with "Warning:" with counts when more were remembered), emits `"reconnected"` and increments `ReconnectCount()`. With `AutoReconnect = false` the stream stops after the server closes it.
- **No replay:** the server does not resume: messages sent while the socket was down are lost. After `"reconnected"`, fetch a snapshot over REST (orders, positions, balances).
- **Refusals** (handshake status or a `{"code": ...}` frame), whatever `AutoReconnect` says:
  - 401/403: one forced token refresh and a new attempt; a second refusal stops the stream: state `"failed"`, `LastError()` = `*fc.AuthenticationError` or `*fc.ForbiddenError`.
  - 429: wait the frame's `retryAfter` clamped to **at least 30 s and at most 3 minutes** (`fc.WSRateLimitBackoffMs`, `fc.WSRateLimitMaxWaitMs`); the stream server sends no `retryAfter` today, so the wait is 30 s. A 429 at the handshake also waits 30 s. A negative, NaN or infinite value counts as missing.
  - Any other code (or an unreadable one): normal backoff and reconnect.
- **Token refresh:** the server only checks the JWT at connect and never closes a socket whose token expired, so the supervisor re-opens the socket with a fresh token 60 s before the earliest known expiry (`fc.WSTokenRefreshLeadMs`, from `Token.EffectiveExpiresAt`). One wait is at most **24 h** (`fc.WSTokenRefreshMaxWaitMs`; a later expiry is re-checked after 24 h on the same socket, no reconnect). Two proactive refreshes in a row are at least **30 s** apart (`fc.WSTokenRefreshMinIntervalMs`, monotonic clock; a refresh due sooner is delayed, never skipped; the first one after `Connect` is not held). An unknown expiry means no proactive refresh. If the refresh token is no longer usable, the token provider returns an authentication error and the stream fails (`"failed"`): authenticate again with an OTP and reconnect.
- **Bad frames:** a frame that is not a JSON object is **dropped**; no handler sees it and the connection stays up. Frame content is never logged.
- **Callbacks** run on the receive goroutine: keep them short and hand work to your own goroutine or channel. A panic in a callback is recovered and logged; it never stops the stream.

### 7.3 Trading WebSocket (`tradingws`)

- **No reconnect, no resubscribe.** After a drop or a refusal, call `svc.Client().Connect(ctx)` again (the token provider asks the `TokenManager` for a valid token each time) and subscribe again, or open a new service with `tradingws.TradingWS`. Commands waiting at the moment of a close fail with `*fc.WebSocketError` (with `code N, reason "..."` when known).
- **Refusal after the upgrade** (`{"code": 401|403|429|500, "msg": ...}`, HTTP 101 first): `Connect` waits `WithHandshakeGraceMs` for it and returns it as `*fc.TradingWSError`; `Client.Rejection()` keeps it. A 403 here stays `*fc.TradingWSError` (`Status` 403), not `*fc.ForbiddenError`.
- **Signing:** state-changing methods (`order.place`, `order.amend`, `order.cancel`, `order.batchNew`, `order.batchCancel`, `fco.place`, `fco.cancel`, and `Command` / `RequestStream` with such a method; see `IsMutating`) carry an RSA SHA-256 signature of the exact `params` text, inserted verbatim. `EncodingAuto` (default) signs as **hex**, like REST; base64 is used only when you set `WithSignatureEncoding(tradingws.EncodingBase64)`. Queries are not signed. No private key: nothing is sent (fail closed).
- **Refused signature** (`401006`, `401008`, `401013`): `*fc.TradingWSError` is returned at once with the server's `Status` and `ErrorCode`. The command is **never re-sent**, in any encoding mode, and was not executed. Do not re-send it yourself. If every signed command is refused, check that `Config.PrivateKey` is the key registered for the API key and whether it is registered for base64.
- **One frame per command, no retry:** every `Service` method and `Client.Request` sends exactly one frame. A timeout (`WithRequestTimeoutMs`) returns `*fc.WebSocketError` "... (not retried)". A send error returns `*fc.WebSocketError` with text starting `failed to send`. A cancelled `ctx` returns `ctx.Err()`. In all three cases the frame may already have reached the server: **do not send the command again**; first check the order (order events on `order.<account>`, `QueryOrderBook`, or REST `GetTodayOrdersWithOptions`, matching your `clientRequestID`).
- **Two frames per order:** an order command gets an immediate ack (status `PD`); the real outcome comes later as an order event (and, on `RequestStream`, possibly a second frame with the same id). Batch `Success = true` only means accepted.
- **Rate limit:** with `WithRespectRateLimit(true)` (default), when the server reports `remaining` 0 the next command waits for `resetMs` (bounded to 0..1 hour, then capped by `WithMaxRateLimitWaitMs`, default 2 s).
- **Keep-alive:** `ping_pong` every `WithPingIntervalMs` (30 s by default).
- **`SubscribeWithAck` and the `...WithAck` service methods:** wait for the ack and return `*SubscribeAckResult`. `Status` is only `ok` or `error`; `error` or an unrecognised status returns `*fc.TradingWSError` (`ErrorCode` `SUBSCRIBE_ERROR`, SDK-built text). No ack in time or a close while waiting returns `*fc.WebSocketError`; a cancelled `ctx` returns `ctx.Err()`; bad input returns `*fc.ValidationError` before sending. A partly refused subscribe is still `ok`: check `Partial` and `Rejected`. `Unparsed = true` means the result is incomplete. Calls on one client run one at a time; the ack has no id, so an ack arriving after a timeout can be taken by the next subscribe on the same channel: after a timeout, wait and check (`ListSubscription` is on the stream only; on this socket re-check by the events you receive) before subscribing again. Do not run a plain `Subscribe` on the same channel at the same time. Never retried.
- **Events** (`{channel, topic, data}` frames, no id) arrive on `Client.SetOnEvent`; read them with `tradingws.TradingEventFromFrame(frame)` and `Kind()`. `data.eventType` is `orderEvent` / `orderMatchEvent` / `clientPortfolioEvent`.
- **Bad frames:** a non-JSON frame is dropped with one ERROR log line holding only its size ("Dropped a non-JSON trading frame (N bytes)"); the reader stays alive.

---

## 8. Safety rules for generated integration code

Follow all of these when you write code that uses this SDK.

1. **Never hard-code secrets.** `APIKey`, `APISecret`, `PrivateKey`, tokens, OTP codes and account numbers come from a secret store or environment variables. If a required value is missing, stop at startup with a clear error (fail fast); never fall back to a default or a sample value. Do not put real values in tests, comments, examples or sample config; use placeholders such as `YOUR_ACCOUNT_NO`.
2. **Never log secrets or personal data:** no access or refresh token (`AccessToken()`, the string from `EnsureAuthenticated`), OTP, Smart OTP transaction id, `APISecret`, `PrivateKey`, signature, request body, account number, `ClientID` / `Username`, raw frames or whole model objects (the one exception is the masked DEBUG log of the SDK itself, section 2.4, for troubleshooting outside production). Log `SSIError.Code`, `StatusCode` and the error type (`%T`), not `ResponseBody`.
3. **Do not log a non-SDK error verbatim.** A network failure or timeout is returned as the standard Go error (for example `*url.Error`), and its text contains the full request URL with the query string, which can hold an account number. Log `%T` or unwrap to the cause (`errors.As(err, &urlErr)` then `urlErr.Err`). **Exception:** the network errors of the `DownloadOHLC*` functions in their `data/file` (list) step are not `*url.Error`: the text is fixed (`GET /api/v3/data/file failed: connection error`, `timeout`, `TLS verification error` or `canceled`) and has no URL, so `errors.As(err, &urlErr)` does not match there (nor `*net.OpError`, nor an x509 error type). `errors.Is(err, context.Canceled)` and `errors.Is(err, context.DeadlineExceeded)` still work, and the error still has `Timeout() bool`. Every other REST endpoint is unchanged and still returns `*url.Error`.
4. **Never auto-retry money-moving calls.** Do not wrap `PlaceOrder`, `PlaceLimitOrder`, `PlaceMarketOrder`, `PlaceATOOrder`, `PlaceATCOrder`, `ModifyOrderPrice`, `ModifyOrderPriceByOrderID`, `ModifyOrderQuantity`, `ModifyOrderQuantityByOrderID`, `CancelOrder`, `CancelOrderByOrderID`, `PlaceBatchOrders`, `CancelBatchOrders`, `PlaceFcoGtd`, `PlaceFcoStop`, `PlaceFcoStopLimit`, `PlaceFcoTrailingStop`, `PlaceFcoTrailingStopLimit`, `PlaceFcoOco`, `PlaceFcoBullBear`, `CancelFco`, or the trading WebSocket twins (`PlaceOrder`, `AmendOrder`, `CancelOrder`, `PlaceBatchOrders`, `CancelBatchOrders`, `BatchNewOrders`, `BatchCancelOrders`, `PlaceFCO`, `CancelFCO`, `Command`, `Client.Request`, `Client.RequestStream`) in a retry loop or retry policy. The SDK sends them once on purpose. The same applies to any money transfer your application does.
5. **Unknown outcome = check first, never resend blindly.** On a timeout, a connection error, a `failed to send` `*fc.WebSocketError`, a closed socket, a cancelled `ctx`, a 5xx or a `*fc.DuplicateRequestError`: query the order book (REST `GetTodayOrdersWithOptions` or WebSocket `QueryOrderBook`) and the order events, match on your `clientRequestID`, then let the user decide. Only resend with the **same** `clientRequestID` after confirming the order does not exist; a reused id gives 409. Never resend under a new id. A signature refusal (401006/401008/401013) means the command was not executed: fix the key, do not resend automatically.
6. **Always set and keep your own `clientRequestID`** (`trading.WithClientRequestID`, at most 20 characters, unique per order, generated with `crypto/rand`, never `math/rand`) so the order can be found after an unknown outcome.
7. **Prices are `float64`: mind the precision.** Do not compute money with `float64` arithmetic in your code (sums, P&L, fees): use integer VND or a decimal library. For market data read the `...Raw` strings when exact values matter. Order prices are sent as plain decimal text from the `float64` you pass, so pass a value that is exactly the intended price on the exchange tick (for example from an integer VND amount), and validate it before the call.
8. **Treat placing, changing or cancelling an order as a user decision.** Generated code should not decide to trade on its own; show the order and ask for explicit confirmation before calling a state-changing method. Trading and limit approval stays with the responsible person.
9. **Handle the errors with `errors.As`:** `*fc.ValidationError` (fix input; nothing was sent), `*fc.ForbiddenError` (missing scope; do not retry; check it before `*fc.AuthenticationError`), `*fc.ReauthenticationRequiredError` (ask for a new OTP), `*fc.AuthenticationError`, `*fc.RateLimitError` (wait `RetryAfterMs` for reads only), `*fc.DuplicateRequestError`, `*fc.APIError`, `*fc.TradingWSError`, `*fc.WebSocketError`. Fail closed: if an authorization, balance or limit check returns an error, do not proceed.
10. **Use the typed constants** (`trading.OrderSideBuy`, `trading.OrderTypeLO`, `trading.FCOOperatorGreaterOrEqual`, `market.TimeframeDay1`) instead of raw strings, and handle unknown values (they arrive as raw strings).
11. **Build `Config` with `ssi.NewConfig`** and set fields by name; never use a positional `Config` literal.
12. **Context and cancellation:** pass a `context.Context` with a deadline to every `tradingws` call and to `EnsureAuthenticatedWith`. Cancelling a context after a command was written does not un-send it (see rule 5). REST service methods take no context: bound them with `Config.TimeoutMs` (keep it above 0) and `MaxGetRetries`.
13. **Dates:** FCO create `yyyy/MM/dd HH:mm:ss` (window at most 31 days); FCO list, WebSocket order book, master data, securities summary, corporate actions, historical summaries: `yyyy/MM/dd` (`time.Format(fc.DateLayout)`).
14. **Do not call** `GetOHLC1WeekHistorical` / `GetOHLC1MonthHistorical`, the deprecated `ssi.Client` or `ConnectRestOnly`. `DownloadOHLC1Minute` / `DownloadOHLC1Day` no longer exist; use the `DownloadOHLCBy...` functions (4.3), and never log or store the download link (the SDK never exposes it).
15. **Streaming:** after `"reconnected"`, re-fetch state over REST; do not assume no events were missed. Do not branch on `CloseInfo.Reason` or `SubscribeAckResult.Message`. Keep callbacks short.
16. **Least privilege:** request only the API scopes your feature needs; subscribe to one account, not `*`, when you only need one.
17. **Do not disable TLS verification** or bypass the signing path, even in development code.

---

## 9. Code examples

All values are placeholders (`YOUR_*`). Read real values from your secret store; the environment variable names below are examples, not SDK names. Each example is a complete file of a library package `example`.

### 9.1 Configuration with fail-fast secrets, and login

```go
package example

import (
	"errors"
	"fmt"
	"os"

	fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
)

// requireEnv stops at startup when a required value is missing. It never prints the value.
func requireEnv(name string) (string, error) {
	v := os.Getenv(name)
	if v == "" {
		return "", fmt.Errorf("missing required environment variable %s", name)
	}
	return v, nil
}

// NewAuth builds the Config from the environment and logs in with an OTP typed by the user.
// Pass otp "" for market data only.
func NewAuth(otp string) (*ssi.Auth, error) {
	clientID, err := requireEnv("YOUR_CLIENT_ID_VAR")
	if err != nil {
		return nil, err
	}
	apiKey, err := requireEnv("YOUR_API_KEY_VAR")
	if err != nil {
		return nil, err
	}
	apiSecret, err := requireEnv("YOUR_API_SECRET_VAR")
	if err != nil {
		return nil, err
	}

	cfg := ssi.NewConfig(clientID) // never a struct literal
	cfg.APIKey = apiKey
	cfg.APISecret = apiSecret
	cfg.PrivateKey = os.Getenv("YOUR_PRIVATE_KEY_VAR") // needed only to place or cancel orders
	cfg.AcceptLanguage = "en"
	if err := fc.ValidateAcceptLanguage(cfg.AcceptLanguage); err != nil {
		return nil, err
	}

	auth := ssi.NewAuth(cfg)
	if _, err := auth.Authenticate(otp); err != nil {
		auth.Close()
		var forbidden *fc.ForbiddenError
		var authErr *fc.AuthenticationError
		switch {
		case errors.As(err, &forbidden):
			return nil, fmt.Errorf("API key lacks the required scope (code %s)", forbidden.Code)
		case errors.As(err, &authErr):
			return nil, fmt.Errorf("authentication failed (status %d, code %s)", authErr.StatusCode, authErr.Code)
		default:
			return nil, fmt.Errorf("login failed: %T", err) // do not print a network error verbatim
		}
	}
	return auth, nil // caller: defer auth.Close()
}
```

### 9.2 Market data

```go
package example

import (
	"fmt"

	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
)

// PrintDailyCloses prints exact close prices of one month, oldest first.
func PrintDailyCloses(auth *ssi.Auth, symbol string) error {
	data := ssi.NewData(auth)
	bars, err := data.MarketData.GetOHLCAll(symbol, market.TimeframeDay1, market.OHLCQuery{
		FromDate:  "2026/11/01",
		ToDate:    "2026/11/30",
		Ascending: true,
	})
	if err != nil {
		return err
	}
	for _, b := range bars {
		// ClosePriceRaw is the exact text from the server; ClosePrice (float64) is approximate.
		fmt.Println(b.TradingDate, b.ClosePriceRaw)
	}

	info, err := data.MarketData.GetSecuritiesInfo(symbol)
	if err != nil {
		return err
	}
	if info == nil { // nil, nil when the server has no record
		return fmt.Errorf("no securities info for %s", symbol)
	}
	if info.LotSize != nil {
		fmt.Println("lot size:", *info.LotSize)
	}
	return nil
}
```

Downloading OHLC files (see 4.3 for the rules; the example has not been run against the real server):

```go
package example

import (
	"context"
	"errors"
	"fmt"
	"time"

	fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
)

// DownloadMinuteFiles saves the 1m files that cover a range into destDir. The files are whole
// weeks, so filter the rows by date yourself after reading the Parquet files.
func DownloadMinuteFiles(ctx context.Context, auth *ssi.Auth, destDir string) error {
	data := ssi.NewData(auth)
	files, err := data.MarketData.DownloadOHLCByRange(ctx, "SSI", market.TimeframeMinute1,
		"2026/11/02", "2026/11/13", destDir,
		market.WithOverwrite(false), market.WithFileDeadline(10*time.Minute))
	if err != nil {
		var ve *fc.ValidationError
		if errors.As(err, &ve) {
			return fmt.Errorf("fix the arguments: %w", err) // nothing was sent
		}
		return err // no files are returned; run again to continue (files already saved are kept)
	}
	for _, f := range files {
		fmt.Println(f.Path, f.SizeBytes, f.AlreadyExisted, *f.PeriodStart, *f.PeriodEnd)
	}

	// 15m of one year, and the whole 1d history (refreshed, because that file grows every day).
	if _, err = data.MarketData.DownloadOHLCByYear(ctx, "SSI", market.TimeframeMinute15, 2025, destDir); err != nil {
		return err
	}
	_, err = data.MarketData.DownloadOHLCDailyHistory(ctx, "SSI", destDir, market.WithOverwrite(true))
	return err
}
```

### 9.3 Placing a limit order once, and reconciling on doubt

```go
package example

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"

	fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/portfolio"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading"
)

// NewClientRequestID returns a random 16-character idempotency key (the limit is 20).
func NewClientRequestID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// PlaceLimitOnce sends one limit order the user has confirmed. It never retries: on an unknown
// outcome it looks the order up by clientRequestID and leaves the decision to the user.
// priceVND must already be a valid tick price; accountNo comes from your own storage (YOUR_ACCOUNT_NO).
func PlaceLimitOnce(t *ssi.Trading, accountNo, symbol string, qty int, priceVND int64, crid string) error {
	res, err := t.Trading.PlaceLimitOrder(accountNo, symbol, trading.OrderSideBuy, qty, float64(priceVND),
		trading.WithClientRequestID(crid))
	if err == nil {
		log.Printf("order accepted: status=%s", res.Status) // no account number in the log
		return nil
	}

	var vErr *fc.ValidationError
	if errors.As(err, &vErr) {
		return err // nothing was sent: fix the input
	}
	var dup *fc.DuplicateRequestError
	if errors.As(err, &dup) {
		log.Printf("client request id already used today: checking the order book")
	}

	// Unknown outcome (timeout, connection error, 5xx, 409): check before doing anything else.
	orders, qErr := t.Portfolio.GetTodayOrdersWithOptions(accountNo, portfolio.WithSymbol(symbol))
	if qErr != nil {
		return fmt.Errorf("order outcome unknown and the order book query failed (%T)", qErr)
	}
	for _, o := range orders {
		if o.ClientRequestID == crid {
			log.Printf("order exists: status=%s", o.Status)
			return nil
		}
	}
	return errors.New("order outcome unknown: not in today's order book; ask the user before resending with the SAME client request id")
}
```

### 9.4 Streaming market data and order events

```go
package example

import (
	"log"

	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/stream"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/transport"
)

// RunStream blocks until the stream ends. onResync re-reads orders and positions over REST
// after a reconnect, because messages sent during the gap are lost.
func RunStream(auth *ssi.Auth, accountNo string, onResync func()) error {
	s := ssi.NewStream(auth)
	defer s.Disconnect()

	s.Streaming.SetOnData(func(msg interface{}) {
		if m, ok := msg.(*stream.TradeMessage); ok {
			log.Printf("trade %s price=%v qty=%d", m.Symbol, m.Price, m.Quantity)
		}
	})
	s.Streaming.SetOnOrder(func(m *stream.OrderStatusMessage) {
		log.Printf("order status=%s filled=%d", m.Status, m.FilledQuantity) // no account number
	})
	s.Streaming.SetOnConnection(func(e transport.ConnectionEvent) {
		switch e.State {
		case "reconnected":
			go onResync() // keep the callback short
		case "failed":
			log.Printf("stream failed: %T", e.Err)
		}
	})
	s.Streaming.SetOnClose(func(ci transport.CloseInfo) {
		log.Printf("stream closed by the server: code %d", ci.Code) // do not branch on ci.Reason
	})

	if err := s.Connect(); err != nil {
		return err
	}
	if err := s.Streaming.SubscribeSymbolTrade([]string{"SSI", "HPG"}, nil); err != nil {
		return err
	}
	if err := s.Streaming.SubscribeOrderStatus(accountNo, nil); err != nil {
		return err
	}
	s.Wait(nil)
	return s.Streaming.LastError()
}
```

### 9.5 Trading WebSocket

```go
package example

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/portfolio"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/tradingws"
)

// PlaceOverWS places one confirmed limit order over the trading WebSocket (signature mode auto = hex).
func PlaceOverWS(ctx context.Context, auth *ssi.Auth, accountNo, symbol string, qty int, priceVND int64, crid string) error {
	ws, err := tradingws.TradingWS(ctx, auth)
	if err != nil {
		return err
	}
	defer ws.Close()

	ws.Client().SetOnEvent(func(frame map[string]interface{}) {
		if ev := tradingws.TradingEventFromFrame(frame); ev != nil && ev.Kind() == tradingws.TradingEventKindOrder {
			log.Printf("trading event: %v", ev) // String() prints only the kind
		}
	})
	ack, err := ws.SubscribeOrderEventsWithAck(ctx, accountNo, tradingws.WithAckTimeoutMs(5000))
	if err != nil {
		return err
	}
	if ack.Partial || ack.Unparsed {
		log.Printf("order events only partly confirmed (subscribed=%d)", ack.Subscribed)
	}

	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := ws.PlaceOrder(cctx, accountNo, symbol, trading.OrderSideBuy, qty, float64(priceVND), trading.OrderTypeLO, crid)
	if err == nil {
		log.Printf("order acknowledged: status=%s", res.Status) // PD; the outcome arrives as an order event
		return nil
	}

	var wsErr *fc.TradingWSError
	if errors.As(err, &wsErr) {
		// The server answered with an error frame (for example a refused signature 401006/401008/401013).
		// The command was refused and the SDK did not re-send it. Do not re-send it yourself.
		return fmt.Errorf("order refused (status %d, code %s)", wsErr.Status, wsErr.ErrorCode)
	}

	// Timeout, "failed to send", closed socket or cancelled ctx: the frame may have reached the server.
	t := ssi.NewTrading(auth)
	orders, qErr := t.Portfolio.GetTodayOrdersWithOptions(accountNo, portfolio.WithSymbol(symbol))
	if qErr != nil {
		return fmt.Errorf("order outcome unknown and the order book query failed (%T)", qErr)
	}
	for _, o := range orders {
		if o.ClientRequestID == crid {
			log.Printf("order exists: status=%s", o.Status)
			return nil
		}
	}
	return errors.New("order outcome unknown: ask the user before resending with the SAME client request id")
}
```

---

## 10. Upgrading from 3.3.2, and known limitations

### 10.1 Upgrade notes (3.3.2 to 3.4.2, from `CHANGELOG.md`)

Changes that can need a code change:

- **REST GET retry is on by default** (`MaxGetRetries` = 3 from `NewConfig`; 502/503/504, connection errors, timeouts; 5 s per wait, 15 s total). Before, only a timeout was retried. A GET timeout is now retried at most 3 times (was 5). A `Config` struct literal has `MaxGetRetries = 0`: no GET retry at all, not even after a timeout. Remove your own GET retry loops; never add one around POST/PUT/DELETE.
- **403 is `*fc.ForbiddenError`** on REST and the stream (was `*fc.AuthenticationError`; a stream `{"code":403}` frame was even reported as 401). `errors.As` with `*AuthenticationError` still matches; a type assertion or type-switch case does not. Test `*ForbiddenError` first. The trading WebSocket keeps `*fc.TradingWSError` (`Status` 403).
- **Market data list functions fail closed:** a body whose `code` is not 200/204 is now `*fc.APIError`, even with a `data` array.
- **Trading WebSocket signature `auto` signs as hex and never re-sends** (was base64, then a hex retry). If your key is registered for base64, pass `tradingws.WithSignatureEncoding(tradingws.EncodingBase64)`. Branch on `ErrorCode`, not on the error text (it changed).
- **New local checks** return `*fc.ValidationError` before sending: `QueryOrderBook` without `FromDate` / `ToDate`; `fco.list` dates with a time (`GetFcoByDate`, `ListFCO`); `GetIndexSummaryHistorical` / `GetBoardSummaryHistorical` with a bad `tradingDate`; year `0000` in any date.
- **Positional struct literals** of structs that gained fields (including `Config`) no longer compile; use field names.
- **Network errors of `DownloadOHLC*` in the `data/file` step are no longer `*url.Error`** (no URL, query or address in the error): `errors.As` to `*url.Error`, `*net.OpError` or an x509 type no longer matches there. Use `errors.Is(err, context.Canceled)` / `context.DeadlineExceeded`, or the error text (see 8 rule 3). Other REST endpoints are unchanged.
- **`DownloadOHLC1Minute` and `DownloadOHLC1Day` are removed** (BREAKING, no alias; they only ever returned `market.ErrNotImplemented`). Use `DownloadOHLCByDate` / `ByRange` / `ByYear` / `DownloadOHLCDailyHistory` (4.3). `market.ErrNotImplemented` stays as a deprecated variable that nothing returns.

Additions: `Config.MaxGetRetries`, `Config.AcceptLanguage` (opt-in) with `ValidateMaxGetRetries` / `ValidateAcceptLanguage`; `Config.DownloadHosts` with `ValidateDownloadHosts` (`MaxDownloadHosts` 16); the OHLC file download `DownloadOHLCByDate` / `DownloadOHLCByRange` / `DownloadOHLCByYear` / `DownloadOHLCDailyHistory` with `market.OHLCFile` and `market.DownloadOption` (4.3); `transport.CloseInfo` with `SetOnClose` / `LastCloseInfo` on the stream and the trading WebSocket; `tradingws` `SubscribeWithAck`, `SubscribeOrderEventsWithAck`, `SubscribePortfolioEventsWithAck`; typed WebSocket `PlaceBatchOrders` / `CancelBatchOrders`; 41 `...Raw` exact strings on Data REST models (incl. `VolumeRaw`); `portfolio` `...WithOptions` methods (`WithQuerySummary`, `WithSymbol`, `WithOrderStatus`); `EquityAccountBalance.HasXxx` flags; `PortfolioMessage.NotifyID` / `ConnectionID`; `Response.ServerProcessingTime`; `TradingEvent` helpers; `FCOCancelResponse.Username`; `stream.StreamingTypeFCOOrder`; six `ServerErrorCode` constants (401106-401108, 499, 500100, 500101); log level `WARN` (alias `WARNING`).

Other behaviour changes: topic filters `A-B` are lists of codes (up to 100, `_` allowed); reconnect re-sends only what is still subscribed (at most 100 topics); stream 429 wait clamped to 30 s - 3 min; stream proactive token refresh capped at 24 h per wait and at least 30 s apart; `FCOInfo` / `FCOOrderUpdateMessage` no longer print the user identifier; date errors show at most 32 characters of the value; a huge trading WebSocket `resetMs` no longer turns into a negative wait; `SecuritiesInfo.Index` and `SecuritiesSummary.Ceiling` / `Floor` / `RefPrice` marked deprecated (never sent).

### 10.2 Known limitations

- Nothing in 3.4.2 was run against the live server. Statements about the server come from its source code and are not confirmed for the deployed environment.
- Prices and values are `float64` (approximate). Exact text exists only as `...Raw` on Data REST models (not on master data, portfolio, trading or stream models). `Volume int` and other `int` fields cut fractions; on a 32-bit build a value above 2147483647 wraps.
- REST service methods take no `context.Context`.
- `MaxBatchOrders` default 20; the server code default is 50, production not confirmed.
- Four pairs of `ServerErrorCode` constants share a number (400104, 401105, 401114, 401013). The six codes added in 3.4.2 are named after the server text; their meaning is not confirmed.
- IDs read through the generic decoder (for example `PortfolioMessage.NotifyID`) are exact only up to 2^53.
- `SubscribeWithAck`: the ack has no id; a late ack after a timeout can be taken by the next subscribe on the same channel. `Message`, `Rejected`, `Partial` depend on the server's wording; a topic name containing a comma makes a `Count` wrong.
- A `{"code":403}` refusal frame followed by close 1008 does not call the `SetOnClose` callback (the SDK closes first; the error type is still correct).
- REST order book: `GetHistoricalOrders...` does not check the date format or range locally. `WithQuerySummary`, `WithSymbol`, `WithOrderStatus` are passed unchecked.
- `Config.String()` does not print `MaxGetRetries` or `AcceptLanguage`.
- The trading WebSocket does not reconnect or resubscribe, and does not read `Config.Proxy`.
- `1w` / `1M` candles are refused by the server. `DownloadOHLC1Minute` / `DownloadOHLC1Day` were removed in 3.4.2. The OHLC file download (4.3) has not been checked against the real server; the download host, the error codes and the Parquet content come from the server source code only.
- `internal/...` packages (including `internal/util` date helpers) cannot be imported from outside this module.
