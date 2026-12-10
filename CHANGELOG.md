# Changelog

All notable changes to `ssi-sdk-go`. The version lives in `version.go` (`ssisdk.Version`).

Items marked **BREAKING** change behaviour or signatures callers may depend on; the rest are additive or fixes.
This release brings the Go SDK to feature parity with `ssi-sdk-python` 3.3.0. Go-specific notes: services return
`error` (no exceptions), optional server fields are pointers, and unknown options are caught at compile time
through typed fields instead of a runtime `TypeError`.
(Historical note: the paragraph above describes the 3.3.0 release (see the 3.3.0 section below), not 3.4.2; the 3.4.2 notes start right below.)

## 3.4.2 - 2026-12-07

This release changes some **default behaviour** (items marked **DEFAULT CHANGE** under Changed, and the 403 error type)
and makes the market data list functions fail closed. Everything else is additive or a fix, but some of it can still
**need a code change**: new local checks return `*ValidationError` for input the server used to receive (`QueryOrderBook`
without dates, `fco.list` dates with a time, year `0000`), and a positional struct literal of a struct with a new field
(including `Config`) no longer compiles (see Changed and Known limitations). Nothing was run against the live
server. Statements about the server come from the FastConnect source code of this
version and are not confirmed against the deployed environment. The root package is `ssisdk` (imported as `fc` in the
README); `ssi` is the facade package.

### Added
- **`Config.MaxGetRetries`** (see the DEFAULT CHANGE under Changed): `int`, default 3 (`ssisdk.DefaultMaxGetRetries`, set by
  `NewConfig`), `0` turns GET retry off, valid range 0-10 (`ssisdk.MaxAllowedGetRetries`). `ssisdk.ValidateMaxGetRetries(n)`
  checks a value early. A value below 0 or above 10 is refused with `*ValidationError` ("MaxGetRetries must be between 0 and
  10") by the **first REST call** (the constructors return no error); nothing is sent.
- **`*ForbiddenError`** (embeds `AuthenticationError`): returned for HTTP 403 on REST (for example `403100`, no scope) and on
  the streaming WebSocket (handshake refused with 403, or a `{"code":403}` refusal frame; on the stream only when the 403
  persists after the SDK has refreshed the token once and retried). See the Changed note: a plain type
  assertion to `*AuthenticationError` no longer matches a 403. The trading WebSocket does **not** change: it keeps
  `*TradingWSError` with `Status` 403. `NewForbiddenError(message, code, statusCode, responseBody)` builds one, and its
  `Unwrap()` returns the embedded `*AuthenticationError`.
- **`Config.AcceptLanguage` (opt-in)** and `ssisdk.ValidateAcceptLanguage(tag)` (`MaxAcceptLanguageLength` = 35): one language
  tag (`"vi"`, `"en"`, `"en-US"`: ASCII letters, digits and `-`, at most 35 characters). When set, every REST request carries
  one `Accept-Language` header; the server answers in Vietnamese when it contains `vi` and in English otherwise (a 403 for a
  missing scope and a 429 are always English). Default `""`: no header. Any other value (spaces, control characters, CR/LF,
  `,`, `;`, `_`, `*`, non-ASCII) is refused with `*ValidationError` by the first REST call, and the message never contains the
  value. Not sent on the stream or trading WebSocket.
- **Close information:** `transport.CloseInfo{Code int; Reason string}` (`IsNormal()` is true for 1000/1001), with
  `SetOnClose(func(transport.CloseInfo))` and `LastCloseInfo() *transport.CloseInfo` on `stream.Service` (`ssi.Stream.Streaming`),
  `tradingws.Client` and `tradingws.Service`. The callback runs once each time the **server** ends the connection.
  - It is **not** called for a close you start yourself (`Disconnect`, `Close`, token refresh), including a close frame the
    server echoes back.
  - It is **not** called when the server refuses the connection at the handshake (HTTP 403, or a `{"code":403}` frame followed
    by close 1008): the SDK closes the socket itself, and the error you get is `*ForbiddenError`, `*AuthenticationError` or
    `*TradingWSError` (see Known limitations). On the stream a 403 becomes `*ForbiddenError` only after the SDK has refreshed
    the token once and the 403 is still there.
  - Without a close frame: a socket that drops reports code `1006` (`transport.CloseAbnormalClosure`, empty reason); a close
    frame that carries no status code reports `1005`. (Other SDKs use their own code for "no frame"; do not compare the numbers
    across SDKs.)
  - `Reason` is the server's short text, cleaned (control and format characters removed, at most 120 characters / 123 bytes);
    it is informational, not a contract. `LastCloseInfo()` returns a copy, is `nil` before the first close, is reset by a new
    `Connect` and survives an automatic reconnect. A panic in your callback is recovered (logged at debug, type name only).
    Reconnect behaviour is unchanged.
  - The callback runs on the SDK's own goroutine with no lock held: keep it short, and do not call `Disconnect` from it. On
    the trading WebSocket it runs after the commands still waiting were woken.
  - The lower-level `transport.WebSocketClient` has the same `SetOnClose` / `LastCloseInfo`. `transport.NewCloseInfo(code,
    reason)` builds a `CloseInfo` with the reason cleaned and cut (`transport.CloseMaxReasonRunes` = 120,
    `transport.CloseMaxReasonBytes` = 123), and `transport.CloseInfoFromError(err)` reads it from a failed read (any error
    that is not a close frame gives 1006 with no reason).
  - A trading command still waiting when the server closes the socket fails with the same `*WebSocketError` as before, now with
    `(code 1008, reason "...")` added to the message (`errors.As` to `*WebSocketError` still works; it does not become
    `*TradingWSError`).
- **`tradingws.Client.SubscribeWithAck(ctx, channel, topics, opts ...AckOption)`**, `tradingws.Service.SubscribeOrderEventsWithAck(ctx,
  accountNo, opts...)` and `SubscribePortfolioEventsWithAck(ctx, accountNo, opts...)`: subscribe and **wait for the server's ack**.
  They return `*SubscribeAckResult{Method, Channel, Status, Message, Subscribed, Rejected []RejectedCategory, Partial, Unparsed}`.
  `WithAckTimeoutMs(ms)` sets the wait (default: the request timeout).
  - `Status` is only `"ok"` or `"error"`. An `error` ack, or any other status, returns `*TradingWSError` with `ErrorCode`
    `SUBSCRIBE_ERROR` (a constant kept inside `tradingws`). No ack in time, or a close while waiting, returns `*WebSocketError`
    (with the close code and reason when known); a cancelled `ctx` returns `ctx.Err()`. Nothing is retried.
  - `Message` is built by the SDK from the parts it recognised (for example `Subscribed to 2 topic(s). Denied (account): 1
    topic(s)`), not the server's text, because the server writes topic names (account numbers) into that text. Use `Subscribed`,
    `Rejected` and `Partial` rather than `Message`. `Subscribed` and `RejectedCategory.Count` are numbers; `tradingws.AckCountUnknown`
    (`-1`) means the number could not be read. `Unparsed` is true when part of the text was not recognised and was dropped.
  - A partly refused subscribe still has `Status` `"ok"`: check `Partial` and `Rejected`. Categories: `Invalid`,
    `Denied (scope)`, `Denied (account)`, `Rejected (subscription limit reached)` (constants `tradingws.RejectInvalid`,
    `RejectDeniedScope`, `RejectDeniedAccount`, `RejectLimitReached`). Topic names are never in the result, the error or the
    log.
  - The matching ack is consumed by the call and is not passed to `SetOnEvent`; other frames (another channel or method, a
    frame with an `id`) still go there. Bad input (empty channel, no topics or an empty topic, `WithAckTimeoutMs` outside
    1..2147483647) returns `*ValidationError` before anything is sent. A `{"code","msg"}` refusal frame while waiting returns
    that refusal's `*TradingWSError`, with its text cleaned and cut to 200 characters.
  - Calls run one after another on a client (the ack has no `id`). The existing `Subscribe*` methods are unchanged and do not
    wait. `RejectionError` and `Client.Rejection()` still carry the server's text unchanged. See Known limitations for the
    ack-matching limit.
- **`tradingws.Service.PlaceBatchOrders(ctx, orders)` and `CancelBatchOrders(ctx, orders)`** return `*trading.BatchOrderResponse`
  (`BatchRequestID`, `Results[]`; a cancel item also has `ClientCancelID` and `OrderID`). On this WebSocket path the `Success` of
  each `Results[i]` is `true` **only** for the JSON boolean `true` (the text `"true"`, `1`, `null`, an object or a missing key
  all give `false`); an unexpected `result` gives an empty `Results` and no error. `Success = true` only means the server
  accepted that order; its final state arrives as order events. A refused request (for example 503) returns an error after exactly one
  frame; nothing is retried. `BatchNewOrders` / `BatchCancelOrders` are unchanged and still return the raw `*Response`. The
  REST `trading.Service` batch methods keep their lenient parsing of `Success`.
- **`...Raw` string companions for Data REST prices and values** (`json:"-"`, at the end of the struct): `OHLCData` (`OpenPriceRaw`,
  `HighPriceRaw`, `LowPriceRaw`, `ClosePriceRaw`, `ValueRaw`, `VolumeRaw`), `MarketIndexSummary` (14, for example `IndexValueRaw`,
  `TotalTradeValueRaw`), `SecuritiesSummary` (15, for example `AveragePriceRaw`) and `SecuritiesInfo` (6, for example
  `CWExercisePriceRaw`): 40 `...Raw` fields plus `VolumeRaw`. Each holds the number exactly as the Data API sent it (`""` when
  missing or null). The existing `float64` / `*float64` / `int` fields are unchanged and still approximate; read the `...Raw`
  string (and parse it with a decimal library) when you need exact decimals. The server formats `volume` as a decimal (up to 10
  decimal places) and `Volume int` cuts the fraction toward zero, so `VolumeRaw` is the exact value. Other `int` count fields and
  the master data prices are not covered.
- `portfolio.Service`: `GetEquityPositionsWithOptions`, `GetDerivativePositionsWithOptions`, `GetOpenDerivativePositionsWithOptions`,
  `GetClosedDerivativePositionsWithOptions` (option `WithQuerySummary(bool)`, default true) and `GetTodayOrdersWithOptions`,
  `GetHistoricalOrdersWithOptions` (options `WithSymbol`, `WithOrderStatus`, default not sent; a blank value is not sent).
  The option types are `portfolio.PositionOption` and `portfolio.OrderBookOption`. The old methods keep their
  signatures. The values go to the server as they are; the SDK does not interpret `querySummary=false`.
- `portfolio.EquityAccountBalance`: five flags `HasInterestLoan`, `HasOverdueFeeLoan`, `HasAdvanceCashT0`, `HasAdvanceCashT1`,
  `HasDividend`. For equity accounts the server currently sends these five values as `null` (or leaves them out) because its
  cash source has no matching value. The `float64` fields keep their type and read 0, which looks the same as a real 0; a flag
  is true only when that response carried a number. Flags are set per response, not by account type.
- `stream.PortfolioMessage.NotifyID` and `ConnectionID` (strings, empty when missing or null).
- `tradingws.Response.ServerProcessingTime` (`*float64`, milliseconds; only on the direct reply to a command, not on pushes, acks
  or refusal frames); `tradingws.TradingEvent`, `TradingEventFromFrame`, `TradingEventKind` / `TradingEventKindOf` for the broadcast
  frames `{channel, topic, data}` passed to `SetOnEvent` (`String()` / `GoString()` print only the kind, because the topic holds
  an account number).
- `trading.FCOCancelResponse.Username` (string; the user identifier, not printed by `String()` / `%v`).
- `stream.StreamingTypeFCOOrder` (`"fcoEvent"`), the `eventType` of an FCO update. `ParseTradingMessage` is unchanged.
- `ssisdk.ServerErrorCode` constants for six codes: `ErrRefreshTokenWrongType` (401106), `ErrRefreshTokenMissingJTI` (401107),
  `ErrRefreshTokenMissingKeyID` (401108), `ErrRequestCancelled` (499), `ErrTokenClientIDMismatch` (500100) and
  `ErrTokenScopesClaimMissing` (500101). The names follow the server's `msg`; their meaning is not confirmed by the server team,
  and 401106-401108 and 500100/500101 can mean something different in the Data and Trading APIs, so branch on the code **and**
  the API, not on the name alone. They are also in `knownServerErrorCodes` (see Changed).
- Log level `WARN` (alias `WARNING`), see Changed.
- **DEBUG log of REST requests and responses.** With `Config.LogLevel = "DEBUG"` the REST client prints one request line
  (`-->`) and one response line (`<--`) for every HTTP send: method, path, query, headers, body, `status`, `ms`, `size`, and
  `try=k` from the second attempt of one call. Secrets are masked before the line is built: headers outside an allowlist show
  their name only, `Authorization` shows `Bearer [redacted]`, and passwords, API keys and secrets, tokens, OTP/PIN,
  signatures, cookies, customer identity fields, `clientId`, `deviceId`, `username` and every `dataLink` show `[redacted]`.
  An account number keeps its last 3 characters (`***789`); authentication bodies show `[redacted: auth body]`; `code` is
  masked in the request body of a call under `/api/v3/trading/`. A masking error, the 250 ms budget, JSON nested over 64
  levels, a body that claims to be JSON but does not parse and names something sensitive, or a request under
  `/api/v3/trading/` whose JSON does not parse show `[redacted: unable to log body]` (fail closed). Each field is cut to
  4096 bytes after masking (` [truncated N bytes]`) and a body over 4 MiB is skipped. Business data (symbols, prices,
  quantities, order ids, balances) is **not** masked. At any other level nothing extra is printed and no masking work is
  done. The `DownloadOHLC*` functions print every request with `[seg i/N]` (list request i of N planned) and `[file k/M]`
  (file k of the M files of that segment); the list step is printed in full with `dataLink` masked, the download step
  prints metadata only (method, path, `status`, `ms`, `size`: no query, headers, body, link, file name or content).
  **DEBUG logs contain business data such as order contents and balances even though secrets are masked; do not enable
  DEBUG in production, and treat DEBUG logs as sensitive.** Known limits are listed under Known limitations; the rules are
  in `AGENT.md` 2.4 and README section 8.
- **OHLC file download** (`market.Service`): `DownloadOHLCByDate`, `DownloadOHLCByRange`, `DownloadOHLCByYear` (timeframe `1m`
  or `15m`) and `DownloadOHLCDailyHistory` (the single `1d` file). Each takes `ctx` first and `...DownloadOption` last, asks
  the server for one-time download links (`GET data/file`), downloads the Parquet files (`GET data/download`) one after the
  other into a directory you choose, and returns `[]market.OHLCFile`. A file is the server's whole week (`1m`), month (`15m`)
  or the whole history (`1d`), so it can hold rows outside the range you asked for; the SDK does not read or trim Parquet.
  No data gives an empty slice. A failure stops the call at once and returns no files; files finished before it stay on disk.
  Files are written with mode `0600` (applies on Unix only) through a `.part` file that is renamed when complete. The download link and its token
  are never logged, returned or put in an error; the access token is sent only to a permitted host and redirects are not
  followed. See README section 3.1 and `AGENT.md` 4.3 and 9.2.
- `market.OHLCFile`: `Path`, `Symbol`, `Timeframe`, `PeriodStart`, `PeriodEnd` (`*time.Time`, `nil` for `1d`), `SizeBytes`,
  `AlreadyExisted`.
- `market.DownloadOption`: `WithOverwrite(bool)` (default `false`: an existing file is kept), `WithMaxFileBytes(int64)`
  (default 2 GiB), `WithMaxRequests(int)` (default 60: the most `data/file` requests a call plans, one per part of a `1m` range, always one for
  `15m` and `1d`; a new link asked for during a retry is not counted) and `WithFileDeadline(time.Duration)`
  (default 30 minutes per file, all attempts and waits together; running out is a final `*APIError`). A value of 0 or less is
  refused with `*ValidationError`.
- **`Config.DownloadHosts`** (`[]string`, default empty) and `ssisdk.ValidateDownloadHosts` (`ssisdk.MaxDownloadHosts` = 16):
  hosts (`host` or `host:port`, port 443 when omitted) that may serve a download link besides the host name and port of `APIURL`.
  A link is accepted only when both its host and its port match (a link without a port counts as 443 for https). An IP literal
  is accepted only when that exact host and port are listed here; equal to the `APIURL` host is not enough. A bad value is refused with `*ValidationError` by the first request of the
  client. Set it only in `Config`; there is no option for it.
- None of this has been checked against the real server: it is built from the FastConnect source code of this version, and
  the behaviour of the deployed environment (link host, error codes, file contents) is not confirmed.

### Changed
- **DEFAULT CHANGE: REST GET retry is on by default.** A GET is now retried automatically, up to `Config.MaxGetRetries` = 3
  times (at most 4 calls), on HTTP 502/503/504, on connection errors with no response (not TLS/certificate errors) and on
  timeouts. Before, only a timeout was retried. HEAD is retried the same way. Details:
  - The retry count is **one budget** for the three causes. `0` turns all of it off, **including** the retry after a timeout.
  - **Limitation:** the default 3 is set by `NewConfig`. A `Config` built as a struct literal without `NewConfig` has
    `MaxGetRetries = 0`, which means **off** (the same as `TimeoutMs` and `MaxRetries` in a literal). Use `NewConfig`.
    Coming from 3.3.2: such a literal with `MaxRetries > 0` but no `MaxGetRetries` used to retry a GET timeout and now does
    not retry a GET at all until `MaxGetRetries` is set.
  - A timeout retry is still capped by `MaxRetries` (default 5), so a GET timeout is now retried at most 3 times, not 5
    (`min(MaxRetries, MaxGetRetries)`). The wait before a timeout retry is `RetryDelayMs` x 2^(n-1) as before, without jitter, but
    **each wait is now capped at 5 seconds** (before: 2, 4, 8, 16, 32 s with the default delay).
  - Wait before a 5xx / connection-error retry: 0.5 s x 2^(n-1) plus 0 to 25% jitter, at most 5 s each. The total wait of one
    request is at most 15 s (plus the time of the calls themselves, up to `TimeoutMs` each): a caller that needs a short overall
    deadline should use a `context` or set `MaxGetRetries = 0`.
  - `Retry-After` on a 502/503/504 is honoured only when it is a whole number of seconds or an HTTP date in the future, and is
    capped at 10 s; a missing, zero, negative, decimal, past, over-one-day or unreadable value is ignored. (The wait of a 429 is
    unchanged.)
  - Never retried: POST, PUT, DELETE, PATCH (orders, transfers, authentication), 4xx, 500, 429 (it keeps its own wait),
    a call whose `context` was cancelled, and errors the SDK does not recognise. A retry builds a new request with the current
    token, goes through the rate limiter again and does not refresh the token. When the budget runs out you get the error of the
    last attempt, unchanged.
  - `transport.Request.Retry` (a public field of the `transport` package) is not used by the SDK services: `Retry=false` on a GET
    turns all retry off; `Retry=true` on a POST/PUT still replays a **timeout** as before (never a 5xx or connection error), now
    inside the 5 s / 15 s caps and at most 10 times (`ssisdk.MaxAllowedGetRetries`), even when `MaxRetries` is higher.
  - Each retry logs one info line such as `GET retry 1/3 after HTTP 503: waiting 500 ms` (no URL, query, header or token).
- **DEFAULT CHANGE: market data list functions fail closed.** Every list function of `market.Service` (OHLC, indexes, index
  summary, securities by board/index, securities summary, master data, corporate actions) now returns an `*APIError` when the
  response is an object whose `code` is not 200 or 204 (number or string, spaces ignored), **even if it also carries a `data`
  array**; before, such a body could be read as data or as an empty list. `APIError.Code` holds the value (left empty when it is
  longer than 32 characters or not printable ASCII); no body or rows are attached. A 204 empty answer, a body with no `code`,
  `{}` and `{"data":null}` behave as before. A marker `"code":204` still wins over rows next to it.
- **403 is now `*ForbiddenError` (behaviour change for type assertions).** Before, an HTTP 403 and a `{"code":403}` refusal frame
  on the stream came back as `*AuthenticationError` (the frame case was even reported with status 401). Now they are
  `*ForbiddenError` (on the stream only after the SDK has refreshed the token once and the 403 is still there), which
  **embeds** `AuthenticationError`:
  - `errors.As(err, &authErr)` with `*AuthenticationError` still matches a 403 (`StatusCode` 403), so code that uses `errors.As`
    keeps working. Code that uses a **plain type assertion or type switch** (`err.(*AuthenticationError)`,
    `case *AuthenticationError:`) does **not** match a 403 any more: switch to `errors.As`.
  - To tell the two apart, test `*ForbiddenError` first, then `*AuthenticationError` (401, a bad or expired token):
    ```go
    var forbidden *fc.ForbiddenError
    var authErr *fc.AuthenticationError
    switch {
    case errors.As(err, &forbidden): // valid token, missing scope: do not re-authenticate
    case errors.As(err, &authErr):   // 401: authenticate again
    }
    ```
  - A 403 that carries a Smart OTP rejection code (401113/401115/401116) is still `*SmartOTPRejectedError`.
- **Fixed with it:** a stream `{"code":403}` refusal frame used to be reported with status 401.
- `IsKnown()` and `ssisdk.LookupServerErrorCode(n)` now return true for the six codes above (35 known numbers, before 29). No SDK
  code uses the table to map errors or retry, so nothing else changes. An unknown code is still never an error.
- Topic filter of the form `a-b` is a **list of codes joined with `-`**, not an alphabetical range: `trade.ACB-SSI-HPG@tick`
  subscribes to ACB, SSI and HPG. A list holds up to 100 distinct codes (compared ignoring case), each 1 to 64 letters, digits
  or `_`, and each code counts as one of the server's subscriptions per connection (100 by default in the server code; the
  deployed value is not confirmed). A list cannot be combined with `@*`. For `order` and `portfolio` the filter is `*` or one
  account key (letters, digits, `_`, `-`) and is never split. `stream.BuildTopic` accepts these lists and `_`, and refuses a 101st
  code, a code longer than 64 characters and a list with `@*` before anything is sent; `trade.index` candles also accept a list
  of concrete indices (`*` is still refused). `BuildTopics` still builds one topic per code. The error for an invalid filter no
  longer repeats the filter.
- `tradingws.Service.QueryOrderBook`: `OrderBookQuery.FromDate` and `ToDate` are **required** (`YYYY/MM/DD`, `FromDate <= ToDate`).
  A missing, empty or blank value now returns `*ValidationError` before any frame is sent, instead of the server's 400004. The
  signature is unchanged; `from` and `to` are now always in the request.
- `fco.list` (`trading.Service.GetFcoByDate` over REST and `tradingws.Service.ListFCO`) takes **dates only**, `yyyy/MM/dd`. A
  `FromDate` or `ToDate` with a time (`2026/12/01 00:00:00`) now returns `*ValidationError` before any request or frame is sent
  (the server answers 400213); the SDK does not cut the time. An empty value still means no filter. Creating an FCO still
  needs `yyyy/MM/dd HH:MM:SS`.
- `GetIndexSummaryHistorical` and `GetBoardSummaryHistorical` check `tradingDate` locally (a real date in `yyyy/MM/dd`) and
  return `*ValidationError` before any request; the server answers 400213 for the same input.
- Dates: the shared date check now refuses year `0000` (`0000/01/01`) with `*ValidationError` ("... with a year from 0001 to 9999"),
  as the server's validator does, in every place that validates a `yyyy/MM/dd` or `yyyy/MM/dd HH:MM:SS` argument (market data
  history, summaries, master data, corporate actions, FCO list over REST and WebSocket, FCO create). Years 0001 to 9999 and all
  other dates behave as before.
- Date error messages show at most 32 characters of the value you passed, and any character outside printable ASCII is shown as
  `?`, so a bad or hostile value cannot flood or inject into a log line. Which dates are refused and the error type are unchanged.
  Other validation messages that echo a non-date value (symbol, board, operator, interval, ...) are not changed.
- `trading.FCOInfo` and `stream.FCOOrderUpdateMessage` no longer print the user identifier (`ClientID` / `Username`, read from the
  server's `username`) with `%v`, `%+v`, `%#v`, `%s` or a log line, like `FCOCancelResponse`. The fields can still be read and
  `json.Marshal` output is unchanged. Optional numbers of `FCOInfo` now print as their value, not as a pointer address.
- Subscribe acks: when the server answers a subscribe or unsubscribe with `status: ok` but refused part of it (`Invalid`,
  `Denied`, `Rejected (subscription limit reached)`), the SDK logs one line with the category and count only. No event or
  callback is added, and topic names and server text are never logged. `transport.AckErrorCategory` also recognises the
  `Rejected (subscription limit reached)` category in error acks.
- Reconnect: after a reconnect the SDK re-sends only what is still subscribed. An unsubscribe without topics clears that channel,
  channels and topics that differ only in letter case count as one, and at most 100 topics are re-sent (the per-connection
  limit in the server code), with one log line (counts only) when more were remembered. That line is logged at INFO (its text
  starts with "Warning:"), not at the new WARN level, so `LogLevel = "WARN"` hides it. The server does not resume or replay: messages
  sent while the socket was down are lost, and only the subscriptions are restored. The trading WebSocket does not reconnect.
- Logs: the SDK now has a **WARN** level between INFO and ERROR. `LogLevel = "WARN"` (alias `"WARNING"`) used to fall back to INFO
  silently; it is now a real level (with `"ERROR"` the WARN lines are hidden). A WebSocket close with a code other than 1000/1001
  (for example 1006 when the network drops) is logged at **WARN**; 1000/1001 stay at INFO. The line has the code and the short
  cleaned reason only. (Internal: the numeric value of the internal `LevelError` went from 2 to 3; the logger is in `internal` and
  cannot be imported, so no caller is affected.)
- **Network errors of `DownloadOHLC*` in the `data/file` (list) step are no longer `*url.Error`.** A `*url.Error` carries the
  full request URL with its query string, so the list step now returns an error with a fixed text and no URL, query or
  address: `GET /api/v3/data/file failed: <connection error|timeout|TLS verification error|canceled>`. Callers that matched
  a connection failure with `errors.As(err, &urlErr)` (or to `*net.OpError`, or to an x509 error type) no longer match it
  there. `errors.Is(err, context.Canceled)` and `errors.Is(err, context.DeadlineExceeded)` are still true, and the error
  still has `Timeout()` and `Temporary()`. Other REST endpoints are **unchanged** and still return `*url.Error`. Errors the
  server answers (`*APIError`, `*ForbiddenError`, `*RateLimitError`) are unchanged. The ERROR log line of this step shows
  the kind only. In the download step (`data/download`) there was never a `*url.Error`: a connection failure is an
  `*APIError`.
- Overflow guards on the retry arithmetic: `BackoffDelayMs` (reconnect), the 429 wait (`rateWait`), `retryBackoffMs` and
  `retryTimeoutBackoffMs` clamp the exponent before shifting. Results for ordinary inputs are unchanged. Only unusual inputs
  differ: `rateWait` with an attempt below 0 now waits 1000 ms (it used to wait 0 and retry at once) and with 64 or more it
  gives up; `BackoffDelayMs` never exceeds 2147483647 ms and treats a NaN jitter as 0; `retryBackoffMs` with a count of 0 or
  less is the first step (500 ms); `retryTimeoutBackoffMs` no longer returns a negative value for a huge `RetryDelayMs`.
- **Batch limit:** `Config.MaxBatchOrders` stays **20** (the SDK default; a larger batch is refused locally). The comment that said
  "server default 20" was wrong: the FastConnect server code defaults to 50 per batch, and the production value is not confirmed.
  Whether to change the default is left to the person responsible for order limits.
- Docs: the old comment on `DownloadOHLC1Minute` / `DownloadOHLC1Day` that said "the server has no data/file endpoint" was wrong.
  The server has `GET data/file` and `GET data/download`; this SDK now supports them through `DownloadOHLCByDate`,
  `DownloadOHLCByRange`, `DownloadOHLCByYear` and `DownloadOHLCDailyHistory`, and the two old functions are removed (see Added
  and Removed).
  Other comment fixes: the stream frame limit (4096 is only the server's read buffer; the SDK still splits requests at about
  4000 bytes as a precaution), `retryAfter` (the stream server sends none), `stream.OrderStatusMessage` (`Message` is always the
  reject reason; `ErrorCode` is read but the server leaves it empty), the `IntervalMessage.Type` of index candles (always the trade
  type), and the internal `ToInt` helper that fills the `int` fields (it is `int(ToInt64)`: on a 32-bit build a value above
  2147483647 wraps instead of being clamped).
- **DEFAULT CHANGE: trading WebSocket signature mode `auto` signs as hex and never re-sends.** Before, `auto` (the default of
  `tradingws.WithSignatureEncoding`) signed as base64 and, when the server refused the signature (401006/401008/401013), sent the
  same command once more signed as hex and remembered that encoding. A second frame for one order risks a duplicate order, so
  `auto` now signs every signed command (orders, amend, cancel, batch new/cancel, FCO place/cancel, `Command`, `RequestStream`)
  as **hex**, the encoding REST uses, and a refused signature returns `*TradingWSError` at once with the server's `Status` and
  `ErrorCode`; nothing is sent again. The option name `"auto"` and the fixed modes `base64` / `hex` are unchanged (they never
  re-sent). The REST trading service already signed as hex only and never re-sends a refused request; it is unchanged.
  - **Upgrade:** if your key is registered for base64 signatures, every signed command in `auto` now fails with 401006/401008/
    401013: pass `tradingws.WithSignatureEncoding(tradingws.EncodingBase64)`. The message of that error now ends with
    "(signature rejected: signed as hex, the command was not resent; ...)" instead of "(refused with a base64 and a hex
    signature: ...)"; branch on `ErrorCode`, not on the text.
- Version: `ssisdk.Version` is `3.4.2`.

### Fixed
- `tradingws`: a huge `resetMs` from the server (above about 9.2e12 ms) overflowed to a negative wait, so the client was **not**
  held back although the quota was used up (it failed open). `resetMs` is now bounded to 0..1 hour (NaN and negative count as 0)
  before it is converted; the wait is still capped by `WithMaxRateLimitWaitMs` (default 2 s).
- Reconnect and 429 waits no longer overflow, go negative or become NaN for a large or negative attempt count (see the overflow
  guards under Changed).
- A stream `{"code":403}` refusal frame was reported with status 401 (see Changed).
- The wait after a 429 refusal frame on the stream WebSocket (`transport.RateLimitWaitMs`) is now clamped to [30 s, 3 min]
  (`ssisdk.WSRateLimitMaxWaitMs = 180000`, next to the 30 s floor `WSRateLimitBackoffMs`). A `retryAfter` / `retry_after` value
  that is negative, NaN or infinite (as a number or as text such as `"NaN"`, `"Inf"`, `"Infinity"`) is ignored like a missing
  one (`transport.ClassifyRejection` then tries the next key; with none left the wait is 30 s). A 429 without `retryAfter` still
  waits 30 s, and a finite value between 30 and 180 seconds is still honoured. Before, a very large or infinite value made the
  stream wait about 11.6 days (1e9 ms) before reconnecting, and a NaN value relied on an implementation-defined float-to-int
  conversion. (The stream server does not send `retryAfter` in its refusal frame; it is read only in case one is added.)
- Stream proactive token refresh: one wait for the refresh is now at most 24 h (`ssisdk.WSTokenRefreshMaxWaitMs = 86400000`,
  next to `WSTokenRefreshLeadMs`). When the expiry is further away, the SDK waits 24 h and then works the wait out again on the
  same socket (no reconnect, no new token). An expiry from the expiry provider (`transport.WithExpiryProvider`) that is NaN,
  infinite, not positive or too large for an int64 count of milliseconds now counts as unknown (no proactive refresh, as for
  0). Before, such a value went through an implementation-defined float-to-int conversion, and a very distant expiry could
  overflow the timer's `time.Duration`. An expiry less than 24 h away gives the same wait as before, and one already passed or
  within the 60 s lead still refreshes at once.
- `transport.ClassifyRejection`: a refusal frame whose `code` is NaN, infinite or outside the int32 range (for example `1e300`)
  is now treated like an unreadable code (Transient, the usual backoff) instead of going through an implementation-defined
  float-to-int conversion. 401, 403, 429 and other normal codes are classified as before.
- Stream proactive token refresh had no minimum interval: when the token from a refresh was already expired or within the 60 s
  lead, the stream refreshed the token and reconnected again at once, in a tight loop. Two proactive refreshes in a row are now
  at least 30 s apart (`ssisdk.WSTokenRefreshMinIntervalMs = 30000`, next to `WSTokenRefreshMaxWaitMs`, measured on a
  monotonic clock): a refresh due sooner waits for the rest of the interval on the current socket (it is delayed, never
  skipped). The first refresh after `Connect` is not held, a normal expiry gives the same wait as before, `Disconnect` ends the
  wait at once, and the 401/403 and 429 paths are unchanged. One WARN line with the held milliseconds is logged (no token).

### Deprecated
- Marked with `// Deprecated:` because the server does not send them (they stay and read as before): `market.SecuritiesInfo.Index`,
  `market.SecuritiesSummary.Ceiling`, `Floor` and `RefPrice` (each is always empty / zero; use `GetMasterData` for the
  ceiling, floor and reference price). The old `Deprecated` notes on
  `market.DownloadDataRequest` and `market.DownloadData` keep their status; only the reason text was corrected (nothing uses these models; the `DownloadOHLC*` methods return `[]OHLCFile`).
- `market.ErrNotImplemented`: no longer returned by any function (see Removed). The variable stays so code that refers to it
  still compiles; it will be removed in the next major version.

### Removed
- **BREAKING** `market.Service.DownloadOHLC1Minute` and `market.Service.DownloadOHLC1Day` (signature `(symbol string)
  ([]OHLCData, error)`). They only ever returned `market.ErrNotImplemented`, so no caller got data from them, but code that
  calls them no longer compiles. There is no alias. Use `DownloadOHLCByDate`, `DownloadOHLCByRange`, `DownloadOHLCByYear` or
  `DownloadOHLCDailyHistory` (see Added); they return `[]market.OHLCFile` (paths of Parquet files), not `[]OHLCData`. For bars
  in memory use `GetOHLCAll` or `IterOHLC`. This replaces the older notes in this file that say these two functions still
  return `ErrNotImplemented` and that the SDK does not support `data/file` yet; those notes describe earlier states.

### Known limitations
- Four pairs of constants share one number, so `ServerErrorCode` cannot tell them apart: `ErrOTPSendFailed` / `ErrSymbolRequired`
  (400104), `ErrInvalidAPICredential` / `ErrTokenWithoutOTP` (401105), `ErrPushApprovalPending` / `ErrSmartOTPPending` (401114) and
  `ErrSignatureMismatch` / `ErrSignatureInvalid` (401013).
- `stream.PortfolioMessage.NotifyID` (and any id read through the generic decoder, which turns JSON numbers into `float64`) is
  exact only up to 2^53; a larger `notifyId` is read wrongly.
- Batch size: SDK default 20, FastConnect server code default 50, production not confirmed (see Changed).
- Close information: when the server refuses a connection with a `{"code":403}` frame and then closes with 1008, the SDK sees
  the frame first and closes the socket itself, so `OnClose` is not called for that connection (the error type is still correct).
- `SubscribeWithAck`: the ack has no `id`, so it is matched by method and channel. If one call times out, its ack can arrive later and
  be taken by the next subscribe on the same channel; after a timeout, wait and check before subscribing again. `Message`, `Rejected`
  and `Partial` come from the server's ack text and may change with the server version. The server still writes topic names into
  that text; the SDK counts and drops them, but a topic name that contains a comma makes a `Count` wrong. A plain `Subscribe`
  has the same wire form and does not wait in the same queue: do not run it on the same channel while a `SubscribeWithAck`
  is waiting.
- `...Raw` fields are exact only when the server sends the value as a JSON string (the Data API does for these fields). A
  JSON number has already been decoded into `float64` by the REST client, so the `...Raw` text is then the shortest digits
  that round-trip that `float64` (no exponent), not the server's original digits.
- Local checks of the REST order book are thinner than the WebSocket one: `portfolio.Service.GetHistoricalOrdersWithOptions` requires
  `fromDate` and `toDate` but does not check the date format or the range locally (the server answers 400004 / 400009), and
  `portfolio.OrderBookRequest.ToMap()` leaves `from` / `to` out when empty. The public REST functions have no path that sends a
  request without them.
- `WithQuerySummary`, `WithSymbol` and `WithOrderStatus` pass their values to the server unchecked.
- Struct literals: a positional (unkeyed) struct literal of a struct that gained a field no longer compiles; use field names.
  Not every new field is at the end of its struct: in `Config`, `MaxGetRetries` sits between `MaxRetries` and `RetryDelayMs`,
  and `AcceptLanguage` before `AutoReconnect`, so a positional `Config` literal cannot be fixed by appending values at the
  end. None exists in this repository.
- `Config.String()` does not print the new `MaxGetRetries` and `AcceptLanguage`; read the fields directly when checking a
  configuration.
- DEBUG log masking is best effort: JSON nested through 6 or more levels (a JSON text inside a string of another JSON text; in a body, from 7) can leave a secret in
  the query, path or a header; a secret that contains an encoded `&` in the query is cut (`token=A%26B` shows
  `token=[redacted]&B`); broken JSON syntax in the query, path or a header may not be masked; `Basic <credential>` outside the
  `Authorization` header is not masked; prose that contains a sensitive word can be masked too much (`Bearer bonds`,
  `key: lime pie`); a body that claims to be JSON, does not parse and contains a common word such as `key`, `pin` or
  `session` is not shown. The server's `msg` text and the `ResponseBody` of an error are not masked by this feature, so
  server content can reach `Error()` and the ERROR log lines.

### Notes
- Version `3.4.2` (`version.go`). Go 1.22 or later; no new dependency.
- No live server, no real credential and no real account number was used to prepare this release.
- Written from the code of this release; **nothing in this entry is a statement about the deployed server**.

## 3.3.2 - 2026-10-20

### Added
- Corporate actions (`GET /api/v3/data/corporateActions`) as two `market.Service` methods:
  `GetCorporateActions(opts ...CorporateActionsOption)` for today and
  `GetCorporateActionsHistorical(fromDate, toDate string, opts ...CorporateActionsOption)` for a past range (the server
  allows at most 5 days per request). Options: `WithCorporateActionsSymbol(symbol)` (default: every security) and
  `WithCorporateActionsLanguage("vn"|"en")` (default `"vn"`). Both fetch every page (`pageSize` 100, by `pagesCount`) and
  return `[]CorporateAction` (`Symbol`, `EventTitle`, `ExrightDate`, `RecordDate`, `IssueDate`, `Exchange`, `Ratio`, all
  strings as the server sends them; a null or missing field is `""`). Checked on the client before any call: date format,
  `from <= to`, 5-day span, symbol, language. Written from the official API doc; not yet run against the live server.

### Changed
- **BREAKING:** Trading WebSocket is no longer experimental. It is now a normal public package, `tradingws`, with the
  same names, signatures, defaults and behaviour (`TradingWS`, `NewClient`, `NewService`, `Client`, `Service`,
  `Response`, `Option`/`With...`, config `TradingWSDomain` / `TradingWSURL()`). It is still an explicit opt-in:
  `Trading` and `Stream` do not connect to it. `TradingWSError` stays in the root package (`ssisdk`).
  - Old import: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/experimental`
  - New import: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/tradingws`
  - The old package was removed without an alias or a deprecated re-export, so old imports fail to compile.
  - Migration:
    ```go
    import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/tradingws"   // was .../v3/experimental
    svc, err := tradingws.TradingWS(ctx, auth)                       // was experimental.TradingWS(ctx, auth)
    defer svc.Close()                                                // everything else keeps its name
    ```

## 3.3.0 - 2026-10-08

### Security
- Secrets no longer reach logs, `%v`/`%+v`/`%#v` output or error text: `Config`, `auth.Token`, `TokenRequest`,
  `OTPRequest`, `RefreshTokenRequest` and `OTPResponse` implement `String()`/`GoString()` and hide `APIKey`,
  `APISecret`, `PrivateKey`, proxy credentials, tokens, OTP and `transaction_id` (`internal/redact`).
- The REST client logs only method and path; the WebSocket client no longer logs the `Authorization` header, raw
  frames or URL query strings; `APIError` no longer echoes the raw response body or request URL.
- `NewAuth(config)` works on a copy (`Config.Normalized()`); the caller's `Config` is never mutated.
- A malformed proxy URL fails closed (no silent direct connection). The token-refresh call is an ordinary REST call: it carries the stored
  `Authorization` header like every other request (same as the Python SDK; it is never logged).
- TLS verification is always on. The experimental Trading WebSocket accepts `wss://` only and never puts the token in an error.
- **Action for the owner:** older versions could write a Bearer token to the log through the WebSocket client;
  revoke/rotate any token that was logged.

### Added
- `auth`: `EnsureAuthenticated` / `EnsureAuthenticatedWith(ctx, EnsureOptions)` (Smart OTP polling, single-flight
  refresh: concurrent callers make one server call), `RequestOTPTyped` + `OTPResponse`, `PollSmartOTP`,
  `CanRefresh`, `HasRefreshToken`, `IsRefreshTokenExpired`, `ConnectRestOnly`.
- Errors: `SmartOTPPendingError` (HTTP 202 + 401114), `SmartOTPRejectedError` (401113/401115/401116),
  `ReauthenticationRequiredError`, `DuplicateRequestError` (HTTP 409), `TradingWSError`; `RateLimitError` carries
  `StatusCode`, `RetryAfterMs`, `Limit`, `Remaining`, `Reset`. All of them unwrap to their parent (`errors.As`).
  `constant.go` holds the Smart OTP and refresh code sets (`SmartOTPTerminalCodes`, `RefreshReauthCodes`); any
  refresh-token-unusable code (401101-401104, 401106-401108) forces re-authentication.
- `Config`: `TradingAPIDomain` (+ `TradingAPIURL()`; the REST client routes `/api/v3/trading/*` and `/api/v3/account/*`
  there and shares the token and rate limiter), `TradingWSDomain` (+ `TradingWSURL()`, `wss://<domain>/ws/v3/trading`),
  `UserAgent`, `AutoReconnect`, `OTPPollIntervalMs`, `OTPPollMaxWaitMs`, `MaxBatchOrders` (default 20), `Proxy`.
  Blank values fall back to the defaults in `constant.go`. `Proxy` applies to REST; the experimental Trading WebSocket
  uses the standard proxy environment variables.
- Market data: `IterOHLC` (callback iterator) / `GetOHLCAll`; `OHLCQuery` struct; `securitiesSummary` and `masterdata`
  follow `pagesCount`; foreign-trade fields on `MarketIndexSummary`; `StockType` on `SecuritiesInfo`; optional
  `Ceiling`/`Floor`/`RefPrice` on `SecuritiesSummary`; `AllowedTimeframes`. Minute/hour OHLC with a `to` after today is
  cut to end of today; bare dates are completed to `00:00:00` / `23:59:59`; `page`/`size` < 1 are refused locally.
- Trading: `PlaceBatchOrders` / `CancelBatchOrders` (`POST`/`DELETE /order/batch`, at most `Config.MaxBatchOrders`,
  signed over the whole body, `BatchOrderResponse`); `GetFcoStatusHistory`; `WithClientRequestID` option on every
  `Place*Order` (idempotency key; one is generated when omitted); `WithOTPCode` option on every `PlaceFco*` and `CancelFco`;
  `PayloadBuilder` builds and validates every request body; signing verifies its own result; one shared FCO field parser
  (`ParseFCOCommon`) for REST and stream models; `OrderStatus` lists every status the servers emit.
- Streaming: typed callbacks `SetOnMarketFlag`, `SetOnIndexSummary`, `SetOnOrder`, `SetOnOrderMatch`, `SetOnPortfolio`
  (alongside `SetOnData`/`SetOnTrading`, which receive everything, typed); `SetOnConnection` (`ConnectionEvent`:
  connected / reconnected / disconnected / failed); `IsConnected`, `ReconnectCount`, `LastError`; `ListSubscription`,
  `SubscribeMarket`, `SubscribeIndexTrade`, `SubscribeIndexSummary`, `UnsubscribeOrderStatus`, `UnsubscribePortfolio`,
  `UnsubscribeAll`; clearer aliases `SubscribeOrders`, `SubscribeIndexTicks`, `SubscribeMasterData`,
  `SubscribeSessionFlag` and their `Unsubscribe...`. New messages `OrderMatchMessage`, `MarketDataMessage`,
  `IndexSummaryMessage`, `IndexTickMessage`; position fields on `PortfolioMessage`; open/high/low/average on `TradeMessage`.
  Topic codes are upper-cased and validated (`stream/topic.go`).
- Streaming connections are supervised: reconnect with capped exponential backoff and jitter, a fresh token on every
  connect, a proactive reconnect before the token expires, `{"code","msg"}` refusal frames honoured (401/403: refresh once;
  429: wait at least 30s), automatic resubscribe, old socket always closed before a new one opens. Subscribe frames are
  split under the server's 4096-byte limit.
- REST client follows the server's rate-limit headers: `X-RateLimit-Limit` caps the rate (never above
  `Config.RateLimitPerSecond`), `X-RateLimit-Remaining: 0` rests one second, and a `429` on a `GET` is waited out
  (`Retry-After`, else 1s doubling; at most 3 retries, never over 30s). `POST`/`PUT`/`DELETE` are never replayed.
- New package `experimental` (EXPERIMENTAL Trading WebSocket): signed order/FCO commands over `Config.TradingWSURL()`.
  Not used by `Trading`/`Stream`. Frame `{"id","method","params","signature","timestamp"}`; the params text is signed and
  embedded verbatim; mutating commands without a private key fail closed. `WithSignatureEncoding` (`auto` default: base64
  first, a refusal with 401006/401008/401013 is re-sent once as hex and remembered; `base64`; `hex`), `WithHandshakeGrace`
  (post-upgrade `{"code","msg"}` refusal fails `Connect`), `WithRespectRateLimit` / `WithMaxRateLimitWait` (waits `resetMs`
  at `remaining == 0`, capped at 2s), `WithPingIntervalMs`, `WithRequestTimeoutMs`, `WithUserAgent`. A timed-out command is
  never retried. Services: place/amend/cancel order, batch new/cancel, place/cancel/list FCO, order book, status history,
  `QueryPosition`/`QueryMaxBuySell`/`QueryAccountBalance`/`QueryPPMMRAccount`/`QueryOrderBook`, order and portfolio
  event subscriptions.
- `ssi` facade: `NewAuth`, `NewData`, `NewTrading`, `NewStream` and `Client` helpers.
- Unit tests for every package (signing, token manager incl. concurrency, REST via `httptest`, reconnect/backoff,
  topics, message parsing, payload builders, experimental client over a fake connection). No network is needed.
- `API_METHODS.md` (list of every public method) and an updated `AGENT.md` / `README.md`.

- `ServerErrorCode` enum (`constant.go`, 29 distinct codes, alias names share a number) with `IsKnown()` and
  `LookupServerErrorCode(code)`; an unknown code is reported as not known and never fails.
- Streaming aliases (same names as Python): `SubscribeTrades`, `SubscribeQuotes`, `SubscribeForeignRoom`,
  `SubscribePutThrough`, `SubscribeOddLot`, `SubscribeCandles`, `SubscribeExchangeTrades`,
  `SubscribeIndexConstituents`, `SubscribePositions` and their `Unsubscribe...`, plus `UnsubscribeSessionFlag`.
- `ssi.Auth.EnsureAuthenticatedWith(ctx, auth.EnsureOptions)` exposes the Smart OTP poll options on the wrapper.

### Changed
- **BREAKING: every duration the SDK defines is an integer number of milliseconds with an `Ms` suffix.** The old
  names no longer exist (compile error, no aliases). Defaults changed with the unit (60 s -> 60000 ms, ...).
  `RateLimitError.Limit`/`Remaining`/`Reset` keep the numbers the server sent (not durations the SDK converts).
  The `Retry-After` header and the WebSocket `retryAfter` field are in seconds on the wire and are converted to ms.

  | Old | New |
  |---|---|
  | `Config.Timeout` (s) | `Config.TimeoutMs` (default 60000) |
  | `Config.RetryDelay` (s, float) | `Config.RetryDelayMs` (default 2000) |
  | `Config.OTPPollInterval` (s, float) | `Config.OTPPollIntervalMs` (default 5000) |
  | `Config.OTPPollMaxWait` (s, float) | `Config.OTPPollMaxWaitMs` (default 60000) |
  | `RateLimitError.RetryAfter` (`*float64`, s) | `RateLimitError.RetryAfterMs` (`*int`) |
  | `NewRateLimitError(msg, *float64)` | `NewRateLimitError(msg, *int)` (ms) |
  | `auth.EnsureOptions.PollInterval` (`*time.Duration`) | `auth.EnsureOptions.PollIntervalMs` (`*int`) |
  | `TokenManager.PollSmartOTP(id, time.Duration, n)` | `PollSmartOTP(id, intervalMs int, n)` |
  | `auth.SmartOTPPollInterval` | `auth.SmartOTPPollIntervalMs` (5000) |
  | `ssi.DefaultTimeout` / `DefaultRetryDelay` | `DefaultTimeoutMs` / `DefaultRetryDelayMs` |
  | `DefaultOTPPollInterval` / `DefaultOTPPollMaxWait` | `DefaultOTPPollIntervalMs` / `DefaultOTPPollMaxWaitMs` |
  | `TokenExpirySkewSeconds` | `TokenExpirySkewMs` (30000) |
  | `RateLimitDefaultWait` / `RateLimitMaxWait` | `RateLimitDefaultWaitMs` (1000) / `RateLimitMaxWaitMs` (30000) |
  | `WSReconnectMaxDelay` / `WSRateLimitBackoff` / `WSTokenRefreshLead` | `WSReconnectMaxDelayMs` / `WSRateLimitBackoffMs` / `WSTokenRefreshLeadMs` |
  | `transport.BackoffDelay` / `RateLimitWait` / `SecondsUntilRefresh` | `BackoffDelayMs` / `RateLimitWaitMs` / `MsUntilRefresh` |
  | `ClassifyRejection` second result `*float64` (s) | `*int` (ms) |
  | `Stream.Wait` / `Service.Wait` / `WebSocketClient.Wait(*time.Duration)` | `Wait(timeoutMs *int)` |
  | `Service.Ping(cb, *time.Duration)` | `Ping(cb, intervalMs *int)` |
  | `Service.ListSubscription(time.Duration)` | `ListSubscription(timeoutMs int)` |
  | `experimental.WithRequestTimeout` / `WithHandshakeGrace` / `WithMaxRateLimitWait` / `WithPingInterval` | `...Ms(int)` |
  | `experimental.Call.Next(ctx, time.Duration)` | `Next(ctx, timeoutMs int)` |
- The REST client's DEBUG log carries only the method and path. Request bodies and params (which can hold account
  numbers) are no longer logged, even redacted.
- Token refresh checks that a refresh token exists and is usable before it checks the API credentials, so a session
  without a refresh token reports "No refresh token available" like Python.
- `CancelFco` sends `userAgent` only when `Config.UserAgent` is set; the place payloads still send the default.
- FCO price words ATO/ATC/MTL/MP/MOK/MAK (a string or an `OrderType`, any case, trimmed) always send `priceSlip` 0;
  `LO`/`PLO` and numeric prices keep the slip.
- `portfolio.Order`: side, order type and status are matched case-insensitively and canonicalised; an unknown value is
  kept as sent. A price word in `PriceText` is upper-cased.
- Experimental `QueryOrderBook` validates `from` before `to`, always in that order.
- **BREAKING** `Config.DeviceID` is removed. The `deviceId` of every order/FCO is this machine's id read from the OS
  (`internal/device`: macOS `IOPlatformUUID`, Linux machine-id, Windows `MachineGuid`, else MAC / host name; raw and
  stable). The placeholder MAC is gone. `trading.DefaultDeviceID` / `DefaultUserAgent` are removed.
- **BREAKING** `Authenticate(otp, transactionID...)` is a single call. Smart OTP polling moved to `EnsureAuthenticated`.
- **BREAKING** `EnsureAuthenticated` treats a token with unknown expiry as expired, expires tokens 30s early and returns
  `ReauthenticationRequiredError` when the session cannot be refreshed (401101/401103 clear the stored token).
- **BREAKING** Only `GET` is retried on timeout. `POST`/`PUT`/`DELETE` (auth, OTP, orders, FCO) are sent exactly once.
- **BREAKING** `APIError.Code` is the server's error code when the body has one (HTTP status stays in `StatusCode`).
  HTTP 200 carrying a `code` other than 200/204 is an `APIError`; the empty-result marker `{"code": 204}` yields empty results.
- **BREAKING** `Account.AccountType` is a pointer (`nil` when the server omits it; unknown type kept as the raw string).
- **BREAKING** `Download*` return `ErrNotImplemented` (the server has no `data/file` endpoint yet). (Superseded in 3.4.2: the server exposes `GET data/file` and `GET data/download`, the SDK now supports them through `DownloadOHLCByDate`, `DownloadOHLCByRange`, `DownloadOHLCByYear` and `DownloadOHLCDailyHistory`, and `DownloadOHLC1Minute` / `DownloadOHLC1Day` are removed; see the 3.4.2 section.)
- **BREAKING** `GetOHLC1WeekHistorical` / `GetOHLC1MonthHistorical` return `ValidationError` (the server rejects them, 400210).
- **BREAKING** `GetIndexSummary*`, `GetBoardSummary*` and `GetSecuritiesInfo` return `nil, nil` when nothing is found.
  Optional market fields are pointers.
- **BREAKING** OHLC reads and `IterOHLC`/`GetOHLCAll` use the `OHLCQuery` struct.
- **BREAKING** `portfolio.Order` has `Price` + `PriceText` (word prices ATO/ATC/MP) and `OSQuantity *int`; position/balance
  sections are `nil` when the server sends nothing; `DerivativePositionFromList` / `PositionFromMap` take the account number;
  `DerivativeAccountBalance.CashWithdrawable*` is now `Withdrawable*` (old accessors kept, deprecated). JSON tags are
  removed from the portfolio, trading and stream models (they are parsed explicitly from the server maps).
- **BREAKING** `trading`: request `ToJSON()` returns `(string, error)`; `MaxBuySellRequest.ToMap()` returns an error;
  `MaxBuySellResponse.PurchasePower` (string) is now `PurchasingPower *int` and `MarginRatio *string`; FCO optional fields
  are pointers; `FCOInfo.PriceSlip` is `*float64`; `CancelFco(fcoID, ...FCOOption)` accepts an OTP code; `LO`/`PLO` with
  `price <= 0` is rejected locally.
- **BREAKING** `transport.WebSocketClient` constructor takes options; `Connect` returns after the first connect and then
  supervises the socket; `SetOnData`/`SetOnTrading` deliver typed messages (raw map for unknown frames); `OnResponse`
  callbacks receive acks and no longer replace the data/trading/heartbeat handlers; interval topics accept only
  `tick`/`1m`/`5m`; topics are validated before sending (invalid -> `ValidationError`).
- **BREAKING** Stream parsers are `ParseDataMessage(msg)` / `ParseTradingMessage(msg)` and take the whole frame.
  `OrderStatusMessage` has `Price` + `PriceText` and `ModifiedTime` (was `ModifyTime`); `PortfolioMessage` is reshaped
  (pointer fields); optional numbers are pointers.
  `SubscribeOrderStatus` / `SubscribePortfolio` take an `accountNo` and validate it.
- **BREAKING** `Order.OSQuantity` is `nil` (the server never sends it); `FilledQuantity` and `CancelQuantity` read
  `filledQty` / `cancelQty`.
- FCO: dates must be `YYYY/MM/DD HH:MM:SS` with `from <= to` and a window of at most 31 days; `fco/cancel` sends `deviceId`;
  operators given as `0..4` in responses are parsed; response models tolerate unknown enum values.
- Prices are sent as plain decimal strings (no exponent notation) through `util.FormatPrice`; `quantity` must be a positive
  integer. Market-priced helpers (ATO/ATC/MTL) keep sending `"0"`. Prices stay `float64` in the Go API (public contract);
  they are never concatenated into SQL or compared for money totals by the SDK.
- `GetMaxBuySell` reads `purchasingPower`; derivative responses no longer invent `0` for fields the server leaves out.
  Numeric parsing accepts `"1234.0"` and `"2,493,089"` and rejects inf/nan.
- `RequirePositive` / `RequireNonNegative` reject NaN; new `RequireSymbol`, `RequireExactlyOne`, `RequireDateRange`.

### Deprecated
- `MaxBuySellResponse.PurchasePower` -> `PurchasingPower`; `DerivativeAccountBalance.CashWithdrawable*` -> `Withdrawable*`;
  `PortfolioMessage.TotalAsset`/`CashBalance`/`StockValue` (the server never sends them).

### Removed
- `SubscribeFcoOrderStatus` (the server has no separate FCO order-status topic; FCO changes arrive on `order.<account>`
  as `FCOOrderUpdateMessage`).

### Fixed
- `portfolio.EquityPosition` now carries `T1BuyQuantity` / `T2BuyQuantity` (JSON `t1BuyQuantity` / `t2BuyQuantity`, which
  the server's positions response already returned; a missing field is 0, a numeric string is parsed to `int`).
- `SubscribeBoard`/`SubscribeIndex` (and their `Unsubscribe...`) now send `trade.<code>@*`, `quote.<code>@*` and
  `room.<code>@*`. By the server's routing (`ConnectionManager.IsBasketIndexPattern`/`IsExchangePattern`) a basket
  index or exchange is only fanned out to its symbols with the `@*` interval; the bare `trade.VN30`/`trade.HOSE`
  was acked "ok" but never matched a tick. The topic builder accepts `@*` (`stream.StreamIntervalAll`) for `trade`/`quote`/
  `room`/`put`/`oddlot` with one concrete code. Based on reading the server code (its public docs still show the bare
  form); not yet confirmed against a live server.
- A comma list in one topic (`VNM,FPT`) is rejected with `ValidationError`: the server never splits on commas, so it
  was acked "ok" and matched nothing. Pass a slice of filters instead (one topic each).
- Server quirks the SDK now shields callers from: `/data/ohlc` 400213 on a bare date, minute/hour OHLC with a future `to`,
  `page`/`size` < 1 not validated by the server, a 600-symbol subscribe exceeding the 4096-byte frame limit.
- `market.FLAG` (tail upper-cased) is recognised as the session flag; topic types are matched case-insensitively.
- `trade.index.<code>` ticks are `IndexTickMessage`, not a symbol `TradeMessage`.
- `Disconnect` stops the ping loop (`StopPingLoop`); a non-JSON-object frame no longer breaks the receive loop; the `PING_PONG`
  ack no longer breaks heartbeat parsing.
- `Sign` returns `ValidationError` for a missing or malformed `PrivateKey` (fail closed, no key material in the message).

### Not implemented (by design, pending decisions; same as Python)
- Bulk OHLC download (`DownloadOHLC*`: the server has no `data/file` endpoint yet). (Superseded in 3.4.2: the server exposes `GET data/file` and `GET data/download`, and the SDK now supports them through `DownloadOHLCByDate`, `DownloadOHLCByRange`, `DownloadOHLCByYear` and `DownloadOHLCDailyHistory`; `DownloadOHLC1Minute` / `DownloadOHLC1Day` are removed; see the 3.4.2 section.)
- A dedicated `fcoEvent` stream (same as Python): FCO changes arrive as `FCOOrderUpdateMessage` on `order.<account>`.
- Python-only items with no Go equivalent: sync/async duality (Go calls are blocking; cancel with the `context` passed to
  the experimental client), `__getattr__` delegation and IDE-typing aliases (`PriceLike`, `NumberLike`, ...),
  `TypedDict`s (Go uses structs).
