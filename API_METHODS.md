# API_METHODS.md — every public method

> Taken from the exported methods in the code (v3.4.2). Narrative guides: `README.md` (usage), `AGENT.md` (cheat sheet), `CHANGELOG.md`.
> Every method returns `error` as its last value (omitted below when it is the only return). Prices are `float64`
> and are sent as plain decimal strings (`util.FormatPrice`). Calls are blocking; the services take no `context`
> except the Trading WebSocket (`tradingws`).

Clients (package `ssi`, import `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi`): `NewAuth(cfg)`, `NewData(auth)`,
`NewTrading(auth)`, `NewStream(auth)`, or the one-stop `NewClient(cfg)`. Config comes from `ssisdk.NewConfig(clientID)`.

## Authentication

Reach it through `auth.TokenManager` (the most used ones are also methods on `*ssi.Auth`).

| Method | Signature | What it does |
|---|---|---|
| `Authenticate` | `(otp string, transactionID ...string) (*Token, error)` | One call to obtain an access token with consumer credentials and an OTP. |
| `EnsureAuthenticated` | `(otp string, transactionID ...string) (string, error)` | Return a valid token, refreshing or authenticating as needed (polls Smart OTP). |
| `EnsureAuthenticatedWith` | `(ctx context.Context, opts EnsureOptions) (string, error)` | Same as above with a context and polling options. |
| `ssi.Auth.EnsureAuthenticatedWith` | `(ctx context.Context, opts auth.EnsureOptions) (string, error)` | Wrapper of the method above on `*ssi.Auth`. |
| `Refresh` | `() (*Token, error)` | Get a new access token with the current refresh token. |
| `RequestOTP` | `() (map[string]interface{}, error)` | Request an OTP (normal) or a push (Smart OTP). |
| `RequestOTPTyped` | `() (*OTPResponse, error)` | Same, typed (`TransactionID` exists only for Smart OTP). |
| `PollSmartOTP` | `(transactionID string, intervalMs int, maxRetries int) (*Token, error)` | Poll until the Smart OTP is approved. |
| `SetToken` | `(token *Token)` | Set the token manually. |
| `Token` / `AccessToken` | `() *Token` / `() string` | The current token / its access string. |
| `IsTokenExpired` | `() bool` | Missing or (nearly, 30s skew) expired. |
| `HasRefreshToken` / `CanRefresh` / `IsRefreshTokenExpired` | `() bool` | Refresh-token state. |
| `ConnectRestOnly` | `()` | Mark the manager as REST-only (no streaming token lead). |

## Market data

`data.MarketData` (`*market.Service`).

| Method | Signature | What it does |
|---|---|---|
| `GetOHLC1Minute` / `3Minute` / `5Minute` / `15Minute` / `1Hour` | `(symbol string) ([]OHLCData, error)` | Intraday bars for the latest trading day. |
| `GetOHLC{1,3,5,15}MinuteHistorical`, `GetOHLC1HourHistorical`, `GetOHLC1DayHistorical` | `(symbol, fromDate, toDate string, page, size int) ([]OHLCData, error)` | Bars between two dates. |
| `GetOHLC1WeekHistorical` / `GetOHLC1MonthHistorical` | same | Return `ValidationError` (server rejects, 400210). |
| `GetOHLCAll` | `(symbol string, tf Timeframe, q OHLCQuery) ([]OHLCData, error)` | Every bar in a range across all pages. |
| `IterOHLC` | `(symbol string, tf Timeframe, q OHLCQuery, yield func(OHLCData) bool) error` | Page-by-page iterator; return `false` to stop. |
| `DownloadOHLCByDate` | `(ctx context.Context, symbol string, tf Timeframe, date, destDir string, opts ...DownloadOption) ([]OHLCFile, error)` | Downloads the Parquet file(s) that cover one day (`yyyy/MM/dd`), `tf` is `1m` or `15m`. Same as `DownloadOHLCByRange(date, date)`. |
| `DownloadOHLCByRange` | `(ctx context.Context, symbol string, tf Timeframe, fromDate, toDate, destDir string, opts ...DownloadOption) ([]OHLCFile, error)` | Files for `fromDate`..`toDate` (`yyyy/MM/dd`, inclusive, `toDate` not after today in Vietnam). A file is a whole week (`1m`) or month (`15m`), so it can hold days outside the range. No data: empty slice. |
| `DownloadOHLCByYear` | `(ctx context.Context, symbol string, tf Timeframe, year int, destDir string, opts ...DownloadOption) ([]OHLCFile, error)` | Files of one calendar year (the current year stops at today in Vietnam; a later year is refused). |
| `DownloadOHLCDailyHistory` | `(ctx context.Context, symbol, destDir string, opts ...DownloadOption) ([]OHLCFile, error)` | The single `1d` file with all daily history of the symbol. |
| `GetIndexes` | `() ([]MarketIndexes, error)` | All indexes. |
| `GetIndexesByBoard` | `(board Board) ([]MarketIndexes, error)` | Indexes of one board. |
| `GetIndexSummary` / `GetIndexSummaryHistorical` | `(index string[, tradingDate string]) (*MarketIndexSummary, error)` | `nil, nil` when not found. `tradingDate` must be a real date `yyyy/MM/dd` (checked locally, `*ValidationError`). |
| `GetBoardSummary` / `GetBoardSummaryHistorical` | `(board Board[, tradingDate string]) (*MarketIndexSummary, error)` | `nil, nil` when not found. `tradingDate` is checked like the one above. |
| `GetSecuritiesInfo` | `(symbol string) (*SecuritiesInfo, error)` | One security; `nil, nil` when not found. |
| `GetSecuritiesInfoByIndex` / `ByBoard` | `(index string)` / `(board Board)` `([]SecuritiesInfo, error)` | Securities of an index / board. |
| `GetSecuritiesSummary` / `…Historical` | `(symbol string[, fromDate, toDate string]) ([]SecuritiesSummary, error)` | Summary of a symbol. |
| `GetSecuritiesSummaryByIndex` / `…Historical` | `(index string[, fromDate, toDate string]) ([]SecuritiesSummary, error)` | Summary of an index's members. |
| `GetMasterData` / `GetMasterDataHistorical` | `() / (fromDate, toDate string) ([]MasterData, error)` | Ceiling/floor/reference for all symbols. |
| `GetCorporateActions` / `GetCorporateActionsHistorical` | `(opts ...CorporateActionsOption) / (fromDate, toDate string, opts ...CorporateActionsOption) ([]CorporateAction, error)` | Corporate actions (dividend, bonus, rights issue...), all pages. Today / a range of at most 5 days. Options: `WithCorporateActionsSymbol(symbol)`, `WithCorporateActionsLanguage("vn"\|"en")`. |

**OHLC file download.** `DownloadOption` values: `WithOverwrite(bool)` (default `false`: an existing file is kept and reported with `AlreadyExisted = true`; use `true` to refresh the current week, month or `1d` file), `WithMaxFileBytes(int64)` (default 2 GiB), `WithMaxRequests(int)` (default 60: the most `data/file` requests a call plans, one per part of a `1m` range of up to two months, always one for `15m` and `1d`; a call that needs more is refused before anything is sent, and a new link asked for during a retry is not counted) and `WithFileDeadline(time.Duration)` (default 30 minutes per file). A value of 0 or less is refused with `*ValidationError`. `OHLCFile` has `Path`, `Symbol`, `Timeframe`, `PeriodStart`, `PeriodEnd` (`*time.Time`, `nil` for `1d`), `SizeBytes`, `AlreadyExisted`; it holds no download link or token. The SDK saves the files and does not read Parquet. Files download one after the other; the first error stops the call and returns no files. Errors: bad input or an unusable destination is `*ValidationError`; a failure while saving the file locally (creating the temporary file, refusing an unsafe file name or a path outside `destDir`, flushing, closing or moving it into place) is a plain `*SSIError`, not `*ValidationError` and not `*APIError`. A network failure in the list step (`data/file`) is an error with the fixed text `GET /api/v3/data/file failed: <connection error|timeout|TLS verification error|canceled>`: it is not a `*url.Error` (`errors.Is` with `context.Canceled` / `context.DeadlineExceeded` still works); other REST endpoints still return `*url.Error`. The host and port of the download link must be those of `APIURL` or listed in `Config.DownloadHosts` (see "Config options and errors added in 3.4.2"). `DownloadOHLC1Minute` / `DownloadOHLC1Day` were removed in 3.4.2 (see `CHANGELOG.md`). Nothing here has been checked against the real server.

Since 3.4.2 every list function above returns `*APIError` when the response is an object whose `code` is not 200 or 204 (even with a `data` array). `OHLCData`, `MarketIndexSummary`, `SecuritiesSummary` and `SecuritiesInfo` carry `...Raw string` companions of their price/value fields (40 of them, plus `OHLCData.VolumeRaw`): the number exactly as the Data API sent it, `""` when missing or null. The `float64` / `*float64` / `int` fields are unchanged and approximate. Year `0000` is refused by every date check; `SecuritiesInfo.Index` and `SecuritiesSummary.Ceiling` / `Floor` / `RefPrice` are `Deprecated` (the server does not send them).

## Account

`trading.Account` (`*account.Service`).

| Method | Signature | What it does |
|---|---|---|
| `GetAccountInfo` | `() ([]Account, error)` | Accessible trading accounts. |

## Portfolio

`trading.Portfolio` (`*portfolio.Service`). All take `accountNo string`.

| Method | Signature | What it does |
|---|---|---|
| `GetEquityBalance` | `(accountNo) (*EquityAccountBalance, error)` | Equity balance. Flags `HasInterestLoan`, `HasOverdueFeeLoan`, `HasAdvanceCashT0`, `HasAdvanceCashT1`, `HasDividend` are true only when the response carried a number (the server sends those five as null for equity; the `float64` fields read 0 then). |
| `GetDerivativeBalance` | `(accountNo) (*DerivativeAccountBalance, error)` | Derivative balance. |
| `GetEquityPositions` | `(accountNo) ([]EquityPosition, error)` | Equity positions. |
| `GetDerivativePositions` | `(accountNo) (*AllDerivativePosition, error)` | All derivative positions (open and closed). |
| `GetOpenDerivativePositions` / `GetClosedDerivativePositions` | `(accountNo) ([]DerivativePosition, error)` | Open / closed derivative positions. |
| `GetEquityPPMMR` / `GetDerivativePPMMR` | `(accountNo) (*EquityPPMMR / *DerivativePPMMR, error)` | Purchasing power and margin ratio. |
| `GetTodayOrders` | `(accountNo) ([]Order, error)` | Today's orders. |
| `GetHistoricalOrders` | `(accountNo, fromDate, toDate string) ([]Order, error)` | Orders in a date range. `fromDate` / `toDate` are required; the format is not checked locally (the server answers 400004 / 400009). |
| `GetEquityPositionsWithOptions` | `(accountNo string, opts ...PositionOption) ([]EquityPosition, error)` | `GetEquityPositions` with options. |
| `GetDerivativePositionsWithOptions` | `(accountNo string, opts ...PositionOption) (*AllDerivativePosition, error)` | `GetDerivativePositions` with options. |
| `GetOpenDerivativePositionsWithOptions` / `GetClosedDerivativePositionsWithOptions` | `(accountNo string, opts ...PositionOption) ([]DerivativePosition, error)` | The open / closed variants with options. |
| `GetTodayOrdersWithOptions` | `(accountNo string, opts ...OrderBookOption) ([]Order, error)` | `GetTodayOrders` with options. |
| `GetHistoricalOrdersWithOptions` | `(accountNo, fromDate, toDate string, opts ...OrderBookOption) ([]Order, error)` | `GetHistoricalOrders` with options. |

Options (package `portfolio`): `WithQuerySummary(bool) PositionOption` (default true), `WithSymbol(string)` and `WithOrderStatus(string)` (`OrderBookOption`; not sent when empty). The values go to the server unchecked, and the SDK does not interpret `querySummary=false`. The old methods keep their signatures and call the new ones without options.

## Trading (orders, FCO, batch)

`trading.Trading` (`*trading.Service`). Options: `WithClientRequestID(id)` (`OrderOption`, idempotency key; generated when
omitted) and `WithOTPCode(code)` (`FCOOption`). A private key is required (fail closed).

| Method | Signature | What it does |
|---|---|---|
| `PlaceOrder` | `(accountNo, symbol string, side OrderSide, quantity int, price float64, orderType OrderType, opts ...OrderOption) (*PlaceOrderResponse, error)` | Any order type. |
| `PlaceLimitOrder` | `(accountNo, symbol, side, quantity, price, opts...)` | LO order. |
| `PlaceMarketOrder` / `PlaceATOOrder` / `PlaceATCOrder` | `(accountNo, symbol, side, quantity, opts...)` | MTL / ATO / ATC order. |
| `ModifyOrderPrice` / `ModifyOrderPriceByOrderID` | `(accountNo, clientRequestID \| orderID string, price float64) (*ModifyOrderResponse, error)` | Change the price. |
| `ModifyOrderQuantity` / `ModifyOrderQuantityByOrderID` | `(accountNo, clientRequestID \| orderID string, quantity int) (*ModifyOrderResponse, error)` | Change the quantity. |
| `CancelOrder` / `CancelOrderByOrderID` | `(accountNo, clientRequestID \| orderID string) (*CancelOrderResponse, error)` | Cancel one order. |
| `PlaceBatchOrders` / `CancelBatchOrders` | `(orders []BatchPlaceOrderItem \| []BatchCancelOrderItem) (*BatchOrderResponse, error)` | Signed batch, at most `Config.MaxBatchOrders` (SDK default 20; the server code default is 50; production not confirmed). |
| `GetMaxBuySell` | `(accountNo, symbol string, price *float64) (*MaxBuySellResponse, error)` | Max buy/sell at a price. |
| `GetMaxBuySellAtMarketPrice` | `(accountNo, symbol string) (*MaxBuySellResponse, error)` | Max buy/sell at market. |
| `PlaceFcoGtd` | `(accountNo, symbol, side, quantity, price interface{}, priceSlip float64, fromDate, toDate string, opts ...FCOOption) (*FCOPlaceResponse, error)` | GTD order (`price` is a number or an `OrderType`). |
| `PlaceFcoStop` / `PlaceFcoStopLimit` | `(…, stopPrice, operator FCOOperator, fromDate, toDate, opts...)` | Stop / stop-limit. |
| `PlaceFcoTrailingStop` / `PlaceFcoTrailingStopLimit` | `(…, activePrice, trailingAmount[, priceSlip], fromDate, toDate, opts...)` | Trailing stop / stop-limit. |
| `PlaceFcoOco` | `(…, tpActivePrice, slActivePrice, tpPrice, slPrice interface{}, tpSlip, slSlip, fromDate, toDate, opts...)` | OCO. |
| `PlaceFcoBullBear` | `(…, price interface{}, priceSlip, tpActivePrice, slActivePrice, tpPrice, slPrice interface{}, tpSlip, slSlip, fromDate, toDate, opts...)` | Bull-bear. |
| `CancelFco` | `(fcoID string, opts ...FCOOption) (*FCOCancelResponse, error)` | Cancel a FCO (optional OTP code). |
| `GetFcoByAccountNo` | `(accountNo string, pageIndex, pageSize int) (*FCOListResponse, error)` | FCO list of an account. |
| `GetFcoBySymbol` | `(accountNo, symbol string, pageIndex, pageSize int)` | Filter by symbol. |
| `GetFcoByStatus` / `GetFcoByStatuses` | `(accountNo string, status FCOStatus \| statuses []FCOStatus, pageIndex, pageSize int)` | Filter by processing status. |
| `GetFcoByDate` | `(accountNo, fromDate, toDate string, pageIndex, pageSize int)` | Filter by date range. Dates only, `yyyy/MM/dd`: a value with a time returns `*ValidationError` before any request; empty = no filter. (Placing an FCO still needs `yyyy/MM/dd HH:MM:SS`.) |
| `GetFcoById` | `(accountNo, fcoID string) (*FCOInfo, error)` | One FCO; `nil, nil` when not found. |
| `GetFcoOrderBook` | `(fcoID string, pageIndex, pageSize int) (*FCOOrderBookResponse, error)` | Execution log of a FCO. |
| `GetFcoStatusHistory` | `(fcoID string) ([]FCOStatusHistoryItem, error)` | Status transitions of a FCO. |

## Streaming

`stream.Streaming` (`*stream.Service`). `onResponse transport.MessageHandler` may be `nil`.

| Method | Signature | What it does |
|---|---|---|
| `Connect` / `Disconnect` | `() error` / `()` | Open the socket (returns after the first connect, then supervised) / close it. |
| `Wait` | `(timeoutMs *int)` | Block until closed or the timeout (milliseconds). |
| `Ping` / `StopPingLoop` | `(onResponse, intervalMs *int) error` / `()` | Ping once or start the ping loop. |
| `ListSubscription` | `(timeoutMs int) (map[string][]string, error)` | Ask the server what this connection subscribes to. |
| `SubscribeSymbolTrade` / `Quote` / `Room` / `PutThrough` / `OddLot` | `(symbols []string, onResponse) error` | Per-symbol channels. |
| `SubscribeSymbolOhlcv` | `(symbols []string, interval market.Timeframe, onResponse) error` | OHLCV (`tick`/`1m`/`5m`). |
| `SubscribeSymbol` | `(symbols []string, onResponse) error` | Trade + quote + room. |
| `SubscribeBoard` / `SubscribeIndex` | `(boards []market.Board \| indices []string, onResponse) error` | Whole board / index constituents: trade + quote + room as `<type>.<code>@*` (the server fans out only with `@*`). |
| `SubscribeMarketFlag` | `(onResponse) error` | Session flags. |
| `SubscribeMarket` | `(symbols []string, onResponse) error` | Master data. |
| `SubscribeIndexTrade` | `(indices []string, interval market.Timeframe, onResponse) error` | Ticks of the index itself. |
| `SubscribeIndexSummary` | `(indices []string, onResponse) error` | `indexsummary.<code>`. |
| `SubscribeOrderStatus` / `SubscribePortfolio` | `(accountNo string, onResponse) error` | `order.<account>` / `portfolio.<account>` (account required). |
| `SubscribeOrders` / `SubscribeIndexTicks` / `SubscribeMasterData` / `SubscribeSessionFlag` | as the methods above | Clearer aliases. |
| `SubscribeTrades` / `Quotes` / `ForeignRoom` / `PutThrough` / `OddLot` | `(symbols []string, onResponse) error` | Aliases of the `SubscribeSymbol…` methods. |
| `SubscribeCandles` | `(symbols []string, interval market.Timeframe, onResponse) error` | Alias of `SubscribeSymbolOhlcv`. |
| `SubscribeExchangeTrades` | `(boards []market.Board, onResponse) error` | Alias of `SubscribeBoard`. |
| `SubscribeIndexConstituents` | `(indices []string, onResponse) error` | Alias of `SubscribeIndex`. |
| `SubscribePositions` | `(accountNo string, onResponse) error` | Alias of `SubscribePortfolio`. |
| `Unsubscribe…` | mirrors every `Subscribe…` without `onResponse` | Remove a subscription. |
| `UnsubscribeAll` | `() (map[string][]string, error)` | Drop everything. |
| `IsConnected` / `ReconnectCount` / `LastError` | `() bool` / `() int` / `() error` | Connection state. |
| `LastCloseInfo` | `() *transport.CloseInfo` | The last close the **server** made (a copy; `nil` before the first; reset by `Connect`, kept across a reconnect). |

Topic filters: `A-B` is a **list of codes joined with `-`**, not a range (`trade.ACB-SSI-HPG@tick`): up to 100 distinct codes, each 1-64 letters/digits/`_`, each counting as one subscription of the connection (100 in the server code; the deployed value is not confirmed); not allowed with `@*`. For `order` / `portfolio` the filter is `*` or one account key and is never split. A reconnect re-sends only what is still subscribed (at most 100 topics); the server does not resume or replay.

Callbacks (assign with `SetOn…`):

| Method | Callback type | Receives |
|---|---|---|
| `SetOnData` / `SetOnTrading` | `func(interface{})` | Every typed data / trading message (raw map for unknown frames). |
| `SetOnHeartbeat` | `func(*HeartbeatMessage)` | Heartbeats. |
| `SetOnMarketFlag` | `func(*MarketFlagMessage)` | Session flags. |
| `SetOnIndexSummary` | `func(*IndexSummaryMessage)` | `indexsummary.<code>`. |
| `SetOnOrder` | `func(*OrderStatusMessage)` | `orderEvent`: an order changed status. |
| `SetOnOrderMatch` | `func(*OrderMatchMessage)` | `orderMatchEvent`: a fill. |
| `SetOnPortfolio` | `func(*PortfolioMessage)` | Derivative position updates. |
| `SetOnConnection` | `func(transport.ConnectionEvent)` | connected / reconnected / disconnected / failed. |
| `SetOnClose` | `func(transport.CloseInfo)` | Called once each time the **server** ends the connection: `Code` (`1006` = dropped without a close frame, `1005` = close frame without a status), `Reason` (cleaned, at most 120 characters / 123 bytes; informational). Not called for your own `Disconnect`, nor when the server refuses the handshake (403, or a `{"code":403}` frame then 1008: the SDK closes the socket itself). A panic in the callback is recovered. |

## Trading WebSocket

Package `tradingws` (import `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/tradingws`). `NewClient(rawURL, tokenProvider, privateKey, opts ...Option) (*Client, error)` then `NewService(client, cfg)`.
Options: `WithSignatureEncoding`, `WithRequestTimeoutMs`, `WithUserAgent`, `WithHandshakeGraceMs`, `WithRespectRateLimit`,
`WithMaxRateLimitWaitMs`, `WithPingIntervalMs` (all in milliseconds; `Call.Next(ctx, timeoutMs)`). Every command takes a `context.Context` first.
`WithSignatureEncoding`: `auto` (default) signs as hex, `base64`, `hex`. A refused signature (401006/401008/401013) returns `*TradingWSError`
with the server's code at once; no command is ever re-sent, in any mode.

| Method | Signature | What it does |
|---|---|---|
| `Command` | `(ctx, method string, params interface{}) (*Response, error)` | Any command; first response frame, no retry. |
| `PlaceOrder` | `(ctx, accountNo, symbol, side, quantity, price, orderType, clientRequestID) (*trading.PlaceOrderResponse, error)` | `order.place`. |
| `AmendOrder` | `(ctx, accountNo string, price *float64, quantity *int, orderID, clientRequestID string)` | `order.amend` (price or quantity, not both). |
| `CancelOrder` | `(ctx, accountNo, orderID, clientRequestID string)` | `order.cancel` (exactly one id). |
| `BatchNewOrders` / `BatchCancelOrders` | `(ctx, orders …) (*Response, error)` | `order.batchNew` / `order.batchCancel` (raw reply). |
| `PlaceBatchOrders` | `(ctx, orders []trading.BatchPlaceOrderItem) (*trading.BatchOrderResponse, error)` | `order.batchNew` with a typed reply (`BatchRequestID`, `Results[]`). `Results[i].Success` is true only for the JSON boolean `true` and only means the server accepted that order (its result arrives as order events). One frame, never retried. |
| `CancelBatchOrders` | `(ctx, orders []trading.BatchCancelOrderItem) (*trading.BatchOrderResponse, error)` | `order.batchCancel` with a typed reply (an item also has `ClientCancelID`, `OrderID`). Same rules as above. |
| `PlaceFCO` / `CancelFCO` | `(ctx, params trading.FCOParamsRequest)` / `(ctx, fcoID, code string)` | `fco.place` / `fco.cancel`. |
| `ListFCO` | `(ctx, req *trading.FCOListRequest) (*Response, error)` | `fco.list`. `FromDate` / `ToDate` are dates only (`yyyy/MM/dd`); a value with a time returns `*ValidationError` before any frame. |
| `FCOOrderBook` / `FCOStatusHistory` | `(ctx, fcoID[, pageIndex, pageSize])` | `fco.orderbook` / `fco.statusHistory`. |
| `QueryPosition` | `(ctx, accountNo string, querySummary bool)` | `query.position`. |
| `QueryMaxBuySell` | `(ctx, accountNo, symbol string, price *float64)` | `query.maxBuySell`. |
| `QueryAccountBalance` / `QueryPPMMRAccount` | `(ctx, accountNo string)` | `query.accountBalance` / `query.ppmmrAccount`. |
| `QueryOrderBook` | `(ctx, q OrderBookQuery) (*Response, error)` | `query.orderBook`. `AccountNo`, `FromDate`, `ToDate` (`YYYY/MM/DD`, `FromDate <= ToDate`) are REQUIRED: missing or blank returns `*ValidationError` before any frame. `Symbol`, `OrderStatus`, `PageIndex`, `PageSize` are optional. |
| `SubscribeOrderEvents` / `UnsubscribeOrderEvents` | `(accountNo string) error` | `order.<account>` events. |
| `SubscribePortfolioEvents` / `UnsubscribePortfolioEvents` | `(accountNo string) error` | `portfolio.<account>` events. |
| `SubscribeOrderEventsWithAck` / `SubscribePortfolioEventsWithAck` | `(ctx, accountNo string, opts ...AckOption) (*SubscribeAckResult, error)` | Like the methods above but wait for the server's ack. Calls run one at a time. |
| `Client.SubscribeWithAck` | `(ctx, channel string, topics []string, opts ...AckOption) (*SubscribeAckResult, error)` | Subscribe and wait for the ack. Option `WithAckTimeoutMs(ms int) AckOption` (default: the request timeout). |
| `UnsubscribeAllEvents` | `() error` | Drop every trading subscription. |
| `Client` / `Close` | `() *Client` / `()` | Underlying socket (`SetOnEvent`, `Rejection`, `RateLimit`) / close and wake waiters. |
| `SetOnClose` / `LastCloseInfo` | `(func(transport.CloseInfo))` / `() *transport.CloseInfo` | Same on `tradingws.Service` and `tradingws.Client`: the close code and cleaned reason when the **server** ends the connection (not for your own `Close`; not when the connection is refused at the handshake). A command still waiting then fails with `*WebSocketError` ending in `(code N, reason "...")`. |

`SubscribeAckResult{Method, Channel, Status, Message string; Subscribed int; Rejected []RejectedCategory; Partial, Unparsed bool}` and `RejectedCategory{Category string; Count int}`. `Status` is only `"ok"` or `"error"`: an `error` ack or an unknown status returns `*TradingWSError` (`ErrorCode` `SUBSCRIBE_ERROR`); no ack in time or a close while waiting returns `*WebSocketError`; a cancelled `ctx` returns `ctx.Err()`. `Message` is built by the SDK (the server's text holds topic names); `Subscribed` and `Count` are numbers, `AckCountUnknown` (`-1`) means unreadable. A partly refused subscribe is still `"ok"`: read `Partial` and `Rejected` (categories `Invalid`, `Denied (scope)`, `Denied (account)`, `Rejected (subscription limit reached)`). The ack has no `id`: after a timeout a late ack can be taken by the next subscribe on the same channel. The old `Subscribe*` methods do not wait and are not in the queue.

`Response.ServerProcessingTime` (`*float64`, milliseconds) is set only on the direct reply to a command. Broadcast frames `{channel, topic, data}` reach `Client.SetOnEvent`; `TradingEventFromFrame(frame) *TradingEvent` returns the channel, topic, data and `Kind()` (`TradingEventKindOrder`, `TradingEventKindPortfolio`, `TradingEventKindUnknown`); `TradingEventKindOf(topic)` gives the kind of a topic. `String()` / `GoString()` print only the kind.

## Server error codes

`ssisdk.ServerErrorCode` lists the codes the servers return (alias names share a number, e.g. the Smart OTP and refresh
codes). `code.IsKnown()` and `ssisdk.LookupServerErrorCode(n)` tell whether a number is listed; an unknown code is never an error.
Six names were added in 3.4.2 and are in that table (35 known numbers): `ErrRefreshTokenWrongType` (401106), `ErrRefreshTokenMissingJTI` (401107),
`ErrRefreshTokenMissingKeyID` (401108), `ErrRequestCancelled` (499), `ErrTokenClientIDMismatch` (500100) and `ErrTokenScopesClaimMissing` (500101).
The names follow the server's `msg`; the meaning is not confirmed and can differ between the Data and Trading APIs, so branch on the code and the API.
Four pairs share a number and cannot be told apart: `ErrOTPSendFailed` / `ErrSymbolRequired` (400104), `ErrInvalidAPICredential` / `ErrTokenWithoutOTP` (401105),
`ErrPushApprovalPending` / `ErrSmartOTPPending` (401114), `ErrSignatureMismatch` / `ErrSignatureInvalid` (401013).
`stream.StreamingTypeFCOOrder` (`"fcoEvent"`) is the `eventType` of an FCO update.

## Config options and errors added in 3.4.2

| Name | Where | What it does |
|---|---|---|
| `MaxGetRetries` | `ssisdk.Config` | Retries of a REST `GET` (and `HEAD`) after the first call on 502/503/504, connection errors and timeouts. Default 3, set by `NewConfig` (a struct literal has 0 = off); `0` turns it off, including the timeout retry; valid 0-10 (`ssisdk.MaxAllowedGetRetries`), otherwise `*ValidationError` on the first REST call. `ssisdk.ValidateMaxGetRetries(n)` checks early; `ssisdk.DefaultMaxGetRetries` is 3. `MaxRetries` still caps the timeout retry. POST / PUT / DELETE / PATCH are never retried. |
| `AcceptLanguage` | `ssisdk.Config` | Optional `Accept-Language` for REST: one tag (`vi`, `en`, `en-US`; letters, digits, `-`; at most `ssisdk.MaxAcceptLanguageLength` = 35). `""` = no header. Invalid -> `*ValidationError` on the first REST call. `ssisdk.ValidateAcceptLanguage(tag)` checks early. Not sent on WebSockets. |
| `DownloadHosts` | `ssisdk.Config` | `[]string`, default empty. Hosts (`host` or `host:port`, port 443 when omitted) that may serve an OHLC file download link, besides the host name and port of `APIURL`. A link is accepted only when both its host and its port match (a link without a port counts as 443 for https). An IP literal is accepted only when that exact host and port are listed; equal to the `APIURL` host is not enough. At most `ssisdk.MaxDownloadHosts` = 16 entries. Invalid -> `*ValidationError` on the first REST call. `ssisdk.ValidateDownloadHosts(hosts)` checks early. Set it only in `Config`. |
| `LogLevel` | `ssisdk.Config` | `DEBUG`, `INFO` (default), `WARN` (alias `WARNING`), `ERROR`. `DEBUG` prints one masked request line and one masked response line per REST call (see "DEBUG log of REST requests and responses" below); not for production. |
| `ForbiddenError` | `ssisdk` | HTTP 403 on REST and on the stream WebSocket (handshake 403 or a `{"code":403}` frame). Embeds `AuthenticationError`: `errors.As` to `*AuthenticationError` still matches, a plain type assertion or type switch case does not. The trading WebSocket keeps `*TradingWSError`. |
| `NotifyID`, `ConnectionID` | `stream.PortfolioMessage` | Strings; empty when missing or null. |
| `Username` | `trading.FCOCancelResponse` | The user identifier; hidden from `String()`. `FCOInfo.ClientID` and `stream.FCOOrderUpdateMessage.Username` are hidden the same way. |
| `ServerProcessingTime` | `tradingws.Response` | See Trading WebSocket. |
| `...Raw`, `VolumeRaw` | `market.OHLCData`, `MarketIndexSummary`, `SecuritiesSummary`, `SecuritiesInfo` | The price/value text exactly as the Data API sent it (`""` when missing or null). |
| `HasInterestLoan`, `HasOverdueFeeLoan`, `HasAdvanceCashT0`, `HasAdvanceCashT1`, `HasDividend` | `portfolio.EquityAccountBalance` | True only when the response carried a number. |

## DEBUG log of REST requests and responses (`LogLevel = "DEBUG"`)

**Warning: DEBUG logs contain business data such as order contents and balances even though secrets are masked; do not enable DEBUG in production, and treat DEBUG logs as sensitive.**

With `Config.LogLevel = "DEBUG"` (any case; process-wide, standard error) the REST client prints, for every HTTP send, one request line `-->` and one response line `<--`: method, path, query (decoded, masked), headers, body (masked), `status`, `ms`, `size`, and a ` try=k` suffix from the second attempt of one call. Any other level prints nothing extra and does no masking work. REST only; the WebSockets are not covered. A request or trace id sent by the server is visible in the response headers (`X-Request-Id`, `X-Correlation-Id`, `X-Trace-Id`, `Traceparent`, `Request-Id`, `X-Amzn-Requestid`, `X-Amzn-Trace-Id`).

```text
--> POST /api/v3/trading/order query=- headers={"Accept":"application/json","Authorization":"Bearer [redacted]","Content-Type":"application/json","User-Agent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"} body={"account":"***789","code":"[redacted]","price":70000,"quantity":100,"symbol":"VNM"} size=87
<-- POST /api/v3/trading/order status=200 ms=41 size=77 headers={"Content-Length":"77","Content-Type":"application/json","Date":"Wed, 09 Dec 2026 12:19:27 GMT","X-Request-Id":"req-0001"} body={"code":200,"msg":"ok","data":{"orderId":"123456","accountNo":"***789"}}
```

- **OHLC file download:** each request is printed with `[seg i/N]` (list request i of N planned) and `[file k/M]` (file k of the M files of that segment). The list step (`data/file`) is printed in full with every `dataLink` as `"[redacted]"`; the download step (`data/download`) prints metadata only (method, path, `status`, `ms`, `size`; no query, headers, body, link, file name or content). A new link asked for during a retry carries both tags.
- **Masked as `[redacted]`:** every header outside an allowlist (name shown only); `Authorization` and `Proxy-Authorization` as `Bearer [redacted]`; fields named like password, secret, token, key, signature, OTP, PIN, session, cookie, `dataLink`, credential, `clientId`, `deviceId`, `username` and customer identity fields; `Bearer` tokens and JWT-shaped values in text; authentication bodies (`[redacted: auth body]`); `code` in a request body under `/api/v3/trading/`. An account number keeps its last 3 characters (`***789`). Business data is not masked.
- **Fail closed:** a masking error, the 250 ms budget, JSON nested over 64 levels, a body that claims to be JSON but does not parse and names something sensitive, or a request under `/api/v3/trading/` whose JSON does not parse show `[redacted: unable to log body]` (`headers` and `query` have their own `[redacted: unable to log ...]` text). Each field is cut to 4096 bytes after masking (` [truncated N bytes]`); a body over 4 MiB is skipped.
- **Known limits:** JSON nested through 6 or more levels (a JSON text inside a string of another JSON text; in a body, from 7), an encoded `&` inside a secret in the query (`token=A%26B` shows `token=[redacted]&B`), broken JSON syntax in a query, path or header, and `Basic` outside `Authorization` may not be masked; prose with a sensitive word can be masked too much; a body that claims to be JSON, does not parse and contains `key`, `pin` or `session` is not shown. The server's `msg` and an error's `ResponseBody` are not masked by this feature and can reach `Error()` and the ERROR log lines. Full rules: `AGENT.md` section 2.4.
