# SSI Go SDK

Go SDK cho nền tảng giao dịch chứng khoán SSI. Hỗ trợ REST API và WebSocket streaming.

Phiên bản 3.4.2. Thay đổi và breaking changes: [CHANGELOG.md](CHANGELOG.md). Danh sách method: [API_METHODS.md](API_METHODS.md).

[![Go Reference](https://pkg.go.dev/badge/github.com/SSI-Securities-Inc/ssi-sdk-go.svg)](https://pkg.go.dev/github.com/SSI-Securities-Inc/ssi-sdk-go)
[![Go Version](https://img.shields.io/github/go-mod/go-version/SSI-Securities-Inc/ssi-sdk-go?logo=go)](https://github.com/SSI-Securities-Inc/ssi-sdk-go)
[![Release](https://img.shields.io/github/v/release/SSI-Securities-Inc/ssi-sdk-go)](https://github.com/SSI-Securities-Inc/ssi-sdk-go/releases)
[![License](https://img.shields.io/github/license/SSI-Securities-Inc/ssi-sdk-go)](https://github.com/SSI-Securities-Inc/ssi-sdk-go/blob/main/LICENSE)

## Mục lục

- [Cài đặt](#cài-đặt)
- [Cấu hình](#cấu-hình)
- [Kiến trúc Client](#kiến-trúc-client)
- [Xác thực](#1-xác-thực)
- [Tài khoản](#2-tài-khoản)
- [Dữ liệu thị trường](#3-dữ-liệu-thị-trường)
- [Danh mục đầu tư](#4-danh-mục-đầu-tư)
- [Giao dịch](#5-giao-dịch)
- [Streaming realtime](#6-streaming-realtime)
- [Xử lý lỗi](#7-xử-lý-lỗi)
- [Cấu hình nâng cao](#8-cấu-hình-nâng-cao)
- [API Reference](#api-reference)

---

## Cài đặt

```bash
go get github.com/SSI-Securities-Inc/ssi-sdk-go/v3
```

---

## Cấu hình

Tạo đối tượng `Config` với thông tin xác thực:

```go
import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"

config := ssi.NewConfig("YOUR_CLIENT_ID")
config.APIKey      = "YOUR_API_KEY"
config.APISecret   = "YOUR_API_SECRET"
config.PrivateKey  = "YOUR_PRIVATE_KEY"  // chỉ cần cho Trading
```

**Tất cả tuỳ chọn cấu hình:**

| Tham số | Kiểu | Mặc định | Mô tả |
|---------|------|----------|-------|
| `ClientID` | `string` | *(bắt buộc)* | Client ID xác thực |
| `APIKey` | `string` | `""` | API key từ SSI |
| `APISecret` | `string` | `""` | API secret từ SSI |
| `PrivateKey` | `string` | `""` | Private key để ký lệnh giao dịch |
| `APIURL` | `string` | `"https://api.ssi.com.vn"` | URL REST API |
| `StreamingURL` | `string` | `"wss://stream.ssi.com.vn/ws/v3"` | URL WebSocket streaming |
| `TimeoutMs` | `int` | `60000` | Timeout request (mili-giây). Chỉ `GET` được retry (timeout, 502/503/504, lỗi kết nối); `POST`/`PUT`/`DELETE` (auth, OTP, lệnh) gửi đúng một lần |
| `MaxRetries` | `int` | `5` | Số lần retry timeout tối đa. Với `GET` còn bị kẹp bởi `MaxGetRetries` (`min(MaxRetries, MaxGetRetries)`) |
| `RetryDelayMs` | `int` | `2000` | Delay cơ sở giữa các lần retry timeout (exponential backoff, mili-giây, mỗi lần chờ tối đa 5 giây) |
| `MaxGetRetries` | `int` | `3` | Số lần thử lại một `GET` (sau lần gọi đầu) khi 502/503/504, lỗi kết nối hoặc timeout. `0` = tắt hẳn (kể cả retry timeout); hợp lệ 0-10, ngoài khoảng -> `*fc.ValidationError` ở lần gọi REST đầu tiên. Mặc định 3 do `NewConfig` đặt: `Config` dựng bằng struct literal có `0` (tắt) |
| `AcceptLanguage` | `string` | `""` | Header `Accept-Language` cho REST (một language tag như `vi`, `en`, `en-US`; chữ/số/`-`, tối đa 35 ký tự). Rỗng = không gửi. Server trả tiếng Việt khi có `vi`, mặc định tiếng Anh; 403 thiếu scope và 429 luôn tiếng Anh. Không áp cho WebSocket |
| `RateLimitPerSecond` | `int` | `10` | Giới hạn request/giây (0 = không giới hạn) |
| `LogLevel` | `string` | `"INFO"` | Mức log: DEBUG, INFO, WARN (hoặc WARNING), ERROR. `WARN` trước đây rơi về INFO, nay là mức thật. `DEBUG` in thêm một dòng request và một dòng response (đã che) cho mỗi lần gọi REST, xem mục "Log DEBUG request/response" ở phần 8; không bật ở production |
| `Proxy` | `string` | `""` | URL proxy HTTP/HTTPS cho REST. URL sai -> lỗi (không tự chuyển sang kết nối trực tiếp) |
| `TradingAPIDomain` | `string` | `"https://api.ssi.com.vn"` | Host của REST trading (`/api/v3/trading/*`, `/api/v3/account/*`). Mặc định theo `APIURL` |
| `TradingWSDomain` | `string` | `"wss://api.ssi.com.vn/ws/v3/trading"` | WebSocket đặt lệnh (gói `tradingws`), chỉ `wss://` |
| `MaxBatchOrders` | `int` | `20` | Số lệnh tối đa mỗi batch (lớn hơn bị từ chối ngay tại SDK). 20 là mặc định của SDK; code server mặc định 50, giá trị production chưa xác nhận |
| `UserAgent` | `string` | `""` | User-Agent cho HTTP và payload lệnh |
| `AutoReconnect` | `bool` | `true` | Tự kết nối lại WebSocket streaming khi bị rớt |
| `OTPPollIntervalMs` | `int` | `5000` | Mili-giây giữa các lần poll Smart OTP |
| `OTPPollMaxWaitMs` | `int` | `60000` | Tổng thời gian poll Smart OTP tối đa (mili-giây) |
| `DownloadHosts` | `[]string` | `nil` (rỗng) | Các mục (`host` hoặc `host:port`, bỏ cổng = 443) được phép phục vụ link tải file OHLC, ngoài tên host và cổng của `APIURL`. Link chỉ được nhận khi cả host lẫn cổng khớp (link không ghi cổng tính là 443 với https). Rỗng = chỉ tên host và cổng của `APIURL`. IP literal chỉ được chấp nhận khi đúng host và cổng đó có trong danh sách; trùng host của `APIURL` chưa đủ. Tối đa 16 mục; mỗi mục chỉ ASCII, không có scheme, path, user info hay khoảng trắng; sai -> `*fc.ValidationError` ở lần gọi REST đầu tiên. Chỉ đặt trong `Config`. Cần khi máy chủ tải file không ở host và cổng của API (xem [3.1.1](#311-tải-file-ohlc-parquet)) |

Giá trị trống hoặc không hợp lệ được thay bằng mặc định; `Config` của bạn không bị sửa. `deviceId` của mọi lệnh là mã máy đọc từ hệ điều hành (không còn `Config.DeviceID`).

> `Config`, `Token`, `OTPResponse`... không in secret khi dùng `%v`/`%+v`/`%#v`. Nếu trước đây token từng bị ghi vào log, hãy thu hồi/rotate token đó.

---

## Kiến trúc Client

SDK sử dụng kiến trúc **modular** gồm 4 client chuyên biệt:

| Client | Mô tả | Yêu cầu |
|--------|-------|---------|
| `Auth` | Xác thực & quản lý token. Entry point cho tất cả clients khác. | `Config` |
| `Data` | Dữ liệu thị trường (OHLC, chỉ số, chứng khoán) | `Auth` (không cần OTP) |
| `Trading` | Giao dịch + danh mục + tài khoản | `Auth` (cần OTP) |
| `Stream` | Streaming realtime qua WebSocket | `Auth` (cần OTP) |

**Luồng khởi tạo:**

```
Config → Auth → Authenticate(otp=...) → Data / Trading / Stream
```

`Auth` là client gốc — quản lý REST client và token. Các client `Data`, `Trading`, `Stream` đều nhận `Auth` làm tham số và chia sẻ chung HTTP connection pool.

**Services được cung cấp bởi mỗi client:**

| Client | Service / Field | Truy cập | Mô tả |
|--------|---------|---------|-------|
| `Auth` | `TokenManager` | `auth.TokenManager` | Xác thực, OTP, refresh token |
| `Data` | `MarketData` | `data.MarketData` | OHLC, chỉ số, chứng khoán, securities summary |
| `Trading` | `Trading` | `trading.Trading` | Đặt/sửa/huỷ lệnh, sức mua/bán |
| `Trading` | `Account` | `trading.Account` | Thông tin tài khoản |
| `Trading` | `Portfolio` | `trading.Portfolio` | Số dư, vị thế, sổ lệnh, PPMMR |
| `Stream` | `Streaming` | `stream.Streaming` | Subscribe/unsubscribe realtime data |

### Chỉ dùng dữ liệu thị trường (không cần OTP)

```go
auth := ssi.NewAuth(config)
defer auth.Close()

// Xác thực với chuỗi rỗng khi không dùng OTP
_, err := auth.Authenticate("")
if err != nil {
    log.Fatal(err)
}

data := ssi.NewData(auth)
```

---

## 1. Xác thực

`Auth` là entry point duy nhất. Tất cả clients khác nhận `*Auth` làm tham số.

```go
import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"

auth := ssi.NewAuth(config)
defer auth.Close()
```

### 1.1. Xác thực với OTP (cho Trading & Stream)

```go
token, err := auth.Authenticate("222222")
if err != nil {
    log.Fatal(err)
}
log.Printf("Access token: %s", token.AccessToken)

// Smart OTP Push Notification: truyền transactionID thu được từ RequestOTP
token, err := auth.Authenticate("", "TRANSACTION_ID")
```

`Authenticate` chỉ gọi server **một lần**. Nếu Smart OTP chưa được approve, nó trả `*fc.SmartOTPPendingError`; muốn SDK tự poll, dùng `EnsureAuthenticated` (mục 1.3).

### 1.2. Yêu cầu gửi OTP

```go
result, err := auth.RequestOTP()
if err != nil {
    log.Fatal(err)
}
log.Println(result)
```

**Tài khoản đã kích hoạt Smart OTP có 2 cách để xác thực:**

1. **Approve trên app** — gọi `RequestOTP()` để bắn yêu cầu lên thiết bị,
   lấy `transactionId`, rồi dùng `EnsureAuthenticated("", transactionId)` để
   SDK tự poll cho đến khi user bấm approve.
2. **Lấy mã trực tiếp trên app** — mở app Smart OTP, đọc mã hiển thị sẵn, rồi
   điền thẳng mã đó vào `EnsureAuthenticated("123456")` (hoặc `Authenticate("123456")`)
   — **không cần** gọi `RequestOTP()` trước.

### 1.3. Tự động đảm bảo xác thực (EnsureAuthenticated)

```go
// 1) Refresh nếu có refresh token còn dùng được — không cần otp/transactionID
accessToken, err := auth.EnsureAuthenticated("")

// 2) OTP thường (SMS/email) hoặc mã Smart OTP lấy trực tiếp trên app
accessToken, err := auth.EnsureAuthenticated("222222")

// 3) Smart OTP dạng push-approval (truyền transactionID lấy từ RequestOTP)
otpResult, _ := auth.RequestOTP()
// Lấy transactionID từ otpResult["data"]
accessToken, err := auth.EnsureAuthenticated("", transactionID)
```

Hành vi: token hết hạn trước 30 giây được coi là đã hết hạn, token không rõ hạn dùng coi như hết hạn; nhiều goroutine cùng refresh chỉ tạo **một** request tới server (single-flight). Khi không thể refresh, SDK xoá token và trả `*fc.ReauthenticationRequiredError` — cần OTP mới. Smart OTP bị từ chối/hết hạn trả `*fc.SmartOTPRejectedError`. Dùng `EnsureAuthenticatedWith(ctx, opts)` (có trên cả `auth.TokenManager` và `*ssi.Auth`) khi cần `context` và tuỳ chỉnh poll.

```go
otp, err := auth.RequestOTPTyped() // otp.TransactionID chỉ có với Smart OTP
```

### 1.4. Làm mới token

```go
token, err := auth.Refresh()
if err != nil {
    log.Fatal(err)
}
```

### 1.5. Kiểm tra trạng thái token

```go
if auth.TokenManager.IsTokenExpired() {
    auth.Refresh()
}

accessToken := auth.AccessToken()
```

---

## 2. Tài khoản

`Trading` client cung cấp thông tin tài khoản qua `trading.Account`. Yêu cầu OTP.

```go
auth := ssi.NewAuth(config)
defer auth.Close()

if _, err := auth.Authenticate("222222"); err != nil {
    log.Fatal(err)
}

t := ssi.NewTrading(auth)
```

### 2.1. Lấy danh sách tài khoản

```go
accounts, err := t.Account.GetAccountInfo()
if err != nil {
    log.Fatal(err)
}
for _, acc := range accounts {
    fmt.Printf("%s (%s)\n", acc.AccountNo, acc.AccountType)
}
```

---

## 3. Dữ liệu thị trường

`Data` client cung cấp dữ liệu qua `data.MarketData`. Không cần OTP.

```go
auth := ssi.NewAuth(config)
defer auth.Close()

if _, err := auth.Authenticate(""); err != nil {
    log.Fatal(err)
}

data := ssi.NewData(auth)
```

### 3.1. Dữ liệu OHLC (nến)

**Lấy dữ liệu trong ngày:**

| Method | Timeframe |
|--------|-----------|
| `GetOHLC1Minute(symbol)` | 1 phút |
| `GetOHLC3Minute(symbol)` | 3 phút |
| `GetOHLC5Minute(symbol)` | 5 phút |
| `GetOHLC15Minute(symbol)` | 15 phút |
| `GetOHLC1Hour(symbol)` | 1 giờ |

```go
ohlc, err := data.MarketData.GetOHLC1Minute("SSI")
if err != nil {
    log.Fatal(err)
}
for _, candle := range ohlc {
    fmt.Printf("%s: O=%.0f H=%.0f L=%.0f C=%.0f V=%d\n",
        candle.TradingDate, candle.OpenPrice, candle.HighPrice,
        candle.LowPrice, candle.ClosePrice, candle.Volume)
}
```

**Lấy dữ liệu lịch sử:**

| Method | Timeframe |
|--------|-----------|
| `GetOHLC1MinuteHistorical(symbol, fromDate, toDate, page, size)` | 1 phút |
| `GetOHLC3MinuteHistorical(symbol, fromDate, toDate, page, size)` | 3 phút |
| `GetOHLC5MinuteHistorical(symbol, fromDate, toDate, page, size)` | 5 phút |
| `GetOHLC15MinuteHistorical(symbol, fromDate, toDate, page, size)` | 15 phút |
| `GetOHLC1HourHistorical(symbol, fromDate, toDate, page, size)` | 1 giờ |
| `GetOHLC1DayHistorical(symbol, fromDate, toDate, page, size)` | 1 ngày |
| `GetOHLC1WeekHistorical(symbol, fromDate, toDate, page, size)` | 1 tuần *(trả `*fc.ValidationError`: server từ chối 1w, mã 400210)* |
| `GetOHLC1MonthHistorical(symbol, fromDate, toDate, page, size)` | 1 tháng *(trả `*fc.ValidationError`: server từ chối 1M, mã 400210)* |

Ngày chỉ có `YYYY/MM/DD` được SDK bổ sung thành `00:00:00` / `23:59:59` (server trả 400213 nếu thiếu giờ). Với nến phút/giờ, `to` ở tương lai được cắt về cuối ngày hôm nay. `page`/`size` < 1 bị từ chối ngay tại SDK.

**Lấy toàn bộ nến trong một khoảng (tự duyệt các trang):**

```go
q := market.OHLCQuery{FromDate: "2026/03/01", ToDate: "2026/03/31", Size: 1000}
all, err := data.MarketData.GetOHLCAll("SSI", market.TimeframeDay1, q)

// hoặc duyệt từng nến, return false để dừng sớm
err = data.MarketData.IterOHLC("SSI", market.TimeframeDay1, q, func(c market.OHLCData) bool {
    fmt.Println(c.TradingDate, c.ClosePrice)
    return true
})
```

`GetIndexSummary*`, `GetBoardSummary*`, `GetSecuritiesInfo` trả `nil, nil` khi không có dữ liệu. Muốn tải file nến theo lô (Parquet) thì xem [3.1.1](#311-tải-file-ohlc-parquet).

```go
ohlc, err := data.MarketData.GetOHLC1DayHistorical(
    "SSI", "2026/03/27", "2026/04/22", 1, 100,
)
```

**Tham số historical:** `symbol`, `fromDate`/`toDate` (yyyy/MM/dd), `page` (bắt đầu từ 1), `size` (tối đa 1000).

**Giá và khối lượng chính xác (`...Raw`):** giá/giá trị trong kết quả Data REST là `float64` để tiện dùng nên có thể không chính xác thập phân. Cần giá trị đúng như server gửi thì đọc trường chuỗi `...Raw` tương ứng (`""` khi thiếu hoặc null):

```go
bars, _ := data.MarketData.GetOHLC1DayHistorical("SSI", "2026/03/27", "2026/04/22", 1, 10)
exact := bars[0].ClosePriceRaw // chuỗi đúng như server gửi, ví dụ "26.40"
vol := bars[0].VolumeRaw       // server gửi khối lượng dạng thập phân; Volume (int) cắt phần lẻ về 0
```

`OHLCData`, `MarketIndexSummary`, `SecuritiesSummary` và `SecuritiesInfo` có 40 trường `...Raw` (cộng `OHLCData.VolumeRaw`); các trường `float64`/`*float64`/`int` cũ không đổi, và `...Raw` không nằm trong kết quả `json.Marshal`. Các field đếm kiểu `int` khác và giá trần/sàn/tham chiếu của master data không có `...Raw`.

**Hàm danh sách không nuốt lỗi:** nếu response là object có `code` khác 200/204 (số hoặc chuỗi) thì hàm trả `*fc.APIError`, kể cả khi có kèm `data`. Response 204 rỗng, `{}` và `{"data":null}` vẫn là danh sách rỗng.

### 3.1.1. Tải file OHLC (Parquet)

Bốn hàm của `data.MarketData` tải file nến Parquet về một thư mục. `ctx` là tham số đầu, `...market.DownloadOption` là tham số cuối; kết quả là `[]market.OHLCFile`. Chưa kiểm với server thật: tính năng viết theo mã nguồn FastConnect của phiên bản này.

| Hàm | Dùng cho |
|-----|----------|
| `DownloadOHLCByDate(ctx, symbol, tf, date, destDir, opts...)` | File chứa một ngày (`YYYY/MM/DD`) |
| `DownloadOHLCByRange(ctx, symbol, tf, fromDate, toDate, destDir, opts...)` | File chứa khoảng `fromDate`..`toDate` (cả hai đầu, `YYYY/MM/DD`) |
| `DownloadOHLCByYear(ctx, symbol, tf, year, destDir, opts...)` | File của một năm dương lịch |
| `DownloadOHLCDailyHistory(ctx, symbol, destDir, opts...)` | File nến ngày (`1d`) toàn lịch sử của mã |

`DownloadOHLC1Minute` / `DownloadOHLC1Day` (luôn trả `market.ErrNotImplemented`) đã bị gỡ ở 3.4.2, không có alias. Biến `market.ErrNotImplemented` vẫn còn (đánh dấu deprecated) để mã cũ còn biên dịch được, nhưng không hàm nào trả nó nữa.

```go
import (
    "context"
    "fmt"
    "log"

    "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market"
)

ctx := context.Background()

// Nến 1 phút: các file tuần phủ khoảng này (1m hoặc 15m cho ByDate/ByRange/ByYear)
files, err := data.MarketData.DownloadOHLCByRange(ctx, "SSI", market.TimeframeMinute1,
    "2026/11/02", "2026/11/13", "./ohlc")
if err != nil {
    log.Fatal(err) // không có file nào được trả về khi lỗi
}
for _, f := range files {
    fmt.Println(f.Path, f.SizeBytes, f.AlreadyExisted)
}

// Nến 15 phút của cả năm 2025, ghi đè file có sẵn
_, err = data.MarketData.DownloadOHLCByYear(ctx, "SSI", market.TimeframeMinute15, 2025, "./ohlc",
    market.WithOverwrite(true))

// Nến ngày toàn lịch sử (chỉ qua hàm này), làm mới bản cũ
_, err = data.MarketData.DownloadOHLCDailyHistory(ctx, "SSI", "./ohlc", market.WithOverwrite(true))
```

**Tùy chọn (`market.DownloadOption`):**

| Option | Mặc định | Ý nghĩa |
|--------|----------|---------|
| `WithOverwrite(bool)` | `false` | `false`: file đã có được giữ nguyên, không tải lại (`AlreadyExisted = true`). `true`: ghi đè |
| `WithMaxFileBytes(int64)` | 2 GiB | File lớn hơn bị hủy và xóa |
| `WithMaxRequests(int)` | 60 | Số request `data/file` tối đa mà một lần gọi lập kế hoạch: mỗi đoạn tối đa hai tháng của khoảng 1m là một request (60 request khoảng 10 năm), còn 15m và 1d luôn chỉ một request. Cần nhiều hơn thì bị từ chối trước khi gửi gì. Request xin lại link khi thử lại không tính |
| `WithFileDeadline(time.Duration)` | 30 phút | Tổng thời gian tối đa cho mỗi file, tính cả các lần thử, thời gian chờ và link mới. Hết hạn là lỗi `*fc.APIError`, không thử lại |

Giá trị 0 hoặc âm của ba option số bị từ chối bằng `*fc.ValidationError`.

**`market.OHLCFile`** có 7 trường: `Path` (đường dẫn tuyệt đối), `Symbol`, `Timeframe`, `PeriodStart` / `PeriodEnd` (`*time.Time`, ngày đầu và ngày cuối file phủ; `nil` với file `1d`), `SizeBytes`, `AlreadyExisted`. Không chứa link tải hay token.

**Cần biết khi dùng:**

- Timeframe: `1m` và `15m` cho `ByDate` / `ByRange` / `ByYear`; `1d` chỉ qua `DownloadOHLCDailyHistory` (truyền `1d` vào ba hàm kia là `*fc.ValidationError`). SDK tự xin link tải rồi tải, bạn không thấy link.
- SDK trả file NGUYÊN theo tuần (1m, Thứ Hai-Chủ nhật), theo tháng (15m) hoặc toàn lịch sử (1d). File có thể chứa dữ liệu ngoài khoảng bạn yêu cầu; bạn tự lọc. Khoảng không có dữ liệu cho slice rỗng, không lỗi.
- `toDate` hoặc năm ở tương lai bị từ chối. Năm hiện tại chỉ tải đến hôm nay (giờ Việt Nam, UTC+7). Khoảng 1m dài hơn hai tháng được chia thành nhiều request.
- Mặc định không ghi đè. File của kỳ hiện tại (tuần này, tháng này, file `1d`) tăng dần theo thời gian, nên bản giữ lại có thể thiếu dữ liệu mới nhất; dùng `WithOverwrite(true)` để làm mới.
- File được tạo trong `destDir` (tự tạo nếu chưa có; không được rỗng hoặc chỉ khoảng trắng) với tên do SDK đặt (`SSI_1m_02112026.parquet`, `SSI_15m_112026.parquet`, `SSI.parquet`), quyền `0600` (chỉ có hiệu lực trên Unix). SDK ghi vào file tạm `.part` rồi đổi tên khi xong, nên file dở dang không mang tên cuối. File `.part` chỉ còn lại nếu tiến trình bị kill; xóa tay được.
- Các file tải lần lượt, không song song. Lỗi giữa chừng dừng ngay và không trả kết quả một phần; file đã xong vẫn nằm trên đĩa, nên chạy lại cùng lệnh với `overwrite = false` là tiếp tục từ chỗ dở. Hủy bằng `ctx`.

**Cấu hình `DownloadHosts`:** mặc định SDK chỉ tin link tải trỏ về cùng host và cổng với `APIURL`. Nếu máy chủ tải file ở host hoặc cổng khác, liệt kê mục đó trong `Config`:

```go
config := ssi.NewConfig("YOUR_CLIENT_ID")
config.DownloadHosts = []string{"download.example.com"} // host hoặc host:port (bỏ cổng = 443); IP literal chỉ khi liệt kê đúng host:port
```

**Bảo mật:** link tải chứa token nên SDK không bao giờ in, ghi log hay đưa link vào lỗi. Access token chỉ được gửi tới link có host và cổng hợp lệ (host và cổng của `APIURL`, hoặc có trong `DownloadHosts`); SDK không theo redirect. Lỗi TLS/chứng chỉ không được thử lại; đừng tắt kiểm tra TLS để "né" lỗi này.

**Lỗi:**

| Lỗi | Khi nào |
|-----|---------|
| `*fc.ValidationError` | Đầu vào sai (symbol, timeframe, ngày, năm, option) hoặc đích cục bộ không dùng được (`destDir` rỗng, không ghi được, tồn tại nhưng không phải thư mục / file thường). Chưa gửi gì |
| `*fc.APIError` | Lỗi API, lỗi kết nối ở bước tải file (`data/download`), file vượt `WithMaxFileBytes`, hết hạn chót của file, ghi dữ liệu đã nhận vào file tạm thất bại |
| `*fc.SSIError` (kiểu gốc, không phải `*fc.ValidationError` hay `*fc.APIError`) | Lỗi ghi file cục bộ ở các bước khác: không tạo được file tạm trong `destDir`, không kiểm tra được file đích đã có, SDK từ chối tên file không an toàn hoặc đường dẫn file nằm ngoài `destDir`, không flush, đóng hoặc chuyển được file đã tải xong vào chỗ. Tên file do SDK tự dựng nên hai lỗi từ chối tên và đường dẫn là lớp kiểm tra an toàn, đầu vào thông thường của bạn không gây ra. `errors.As` với `*fc.ValidationError` hoặc `*fc.APIError` không bắt được lỗi này; không thử lại |
| `*fc.ForbiddenError` | 403, ví dụ `403214` (token tải sai/hết hạn/đã dùng): SDK xin link mới một lần, vẫn lỗi thì trả lỗi này |
| `*fc.RateLimitError` | 429 khác `429212`: dừng ngay |

**Lỗi mạng ở bước liệt kê (`data/file`):** không phải `*url.Error` và không phải `*fc.APIError`, mà là một lỗi có thông điệp cố định, không chứa URL, query hay địa chỉ: `GET /api/v3/data/file failed: <connection error|timeout|TLS verification error|canceled>`. Vì vậy `errors.As(err, &urlErr)` (và `*net.OpError`, kiểu lỗi x509) không khớp ở bước này; `errors.Is(err, context.Canceled)` và `errors.Is(err, context.DeadlineExceeded)` vẫn đúng, lỗi vẫn có `Timeout()`. Các endpoint REST khác không đổi và vẫn trả `*url.Error`. Lỗi do server trả (403, 429...) không đổi.

Mã server: `403214` xử lý như trên; `429212` (quá nhiều lượt tải song song) thì chờ (`Retry-After`, nếu không có thì 1 giây nhân đôi mỗi lần) rồi thử lại cùng link; `503207` (server không xác định được token đã dùng chưa) và đứt giữa chừng thì chờ rồi xin link mới; `404214` (không có file) là `*fc.APIError`, không thử lại. Tối đa 3 lần thử mỗi file.

**Tự lọc dữ liệu từ file Parquet:** SDK KHÔNG đọc Parquet. Dùng thư viện Go đọc Parquet thông dụng, ví dụ `github.com/parquet-go/parquet-go` hoặc `github.com/apache/arrow-go` (gói `parquet`), để đọc file rồi giữ lại các dòng nằm trong khoảng bạn cần. Tên và kiểu cột thời gian: xem schema do nhà cung cấp dữ liệu cung cấp. Bạn tự thêm các thư viện này vào module của mình.

### 3.2. Danh sách chỉ số thị trường

```go
indexes, err := data.MarketData.GetIndexes()

import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market"
indexes, err := data.MarketData.GetIndexesByBoard(market.BoardHOSE)
```

### 3.3. Tổng hợp chỉ số (Index Summary)

```go
summary, err := data.MarketData.GetIndexSummary("VNINDEX")
summary, err := data.MarketData.GetIndexSummaryHistorical("VNINDEX", "2026/01/15")
summary, err := data.MarketData.GetBoardSummary(market.BoardHOSE)
summary, err := data.MarketData.GetBoardSummaryHistorical(market.BoardHOSE, "2026/01/15")
```

`tradingDate` của hai hàm `...Historical` phải là ngày có thật theo dạng `yyyy/MM/dd` (kể cả năm 0001-9999); sai thì trả `*fc.ValidationError` ngay, không gửi request (server trả 400213 cho cùng dữ liệu).

### 3.4. Thông tin chứng khoán

```go
info, err := data.MarketData.GetSecuritiesInfo("SSI")
securities, err := data.MarketData.GetSecuritiesInfoByIndex("VN30")
securities, err := data.MarketData.GetSecuritiesInfoByBoard(market.BoardHOSE)
```

### 3.5. Tổng hợp chứng khoán (Securities Summary)

```go
summary, err := data.MarketData.GetSecuritiesSummary("SSI")
summary, err := data.MarketData.GetSecuritiesSummaryHistorical("SSI", "2026/03/01", "2026/03/31")
summary, err := data.MarketData.GetSecuritiesSummaryByIndex("VN30")
summary, err := data.MarketData.GetSecuritiesSummaryByIndexHistorical("VN30", "2026/03/01", "2026/03/31")
```

### 3.6. Master Data (giá trần/sàn/tham chiếu)

SDK tự động phân trang để lấy đầy đủ tất cả các mã:

```go
// Hôm nay
masterData, err := data.MarketData.GetMasterData()

// Khoảng ngày tự chọn
masterHist, err := data.MarketData.GetMasterDataHistorical("2026/08/05", "2026/08/06")

for _, item := range masterData {
    fmt.Printf("%s %s: trần=%.2f sàn=%.2f TC=%.2f\n", item.Board, item.Symbol, item.Ceiling, item.Floor, item.RefPrice)
}
```

### 3.7. Sự kiện quyền (Corporate Actions)

Cổ tức, cổ phiếu thưởng, phát hành thêm... SDK tự động phân trang. Khoảng ngày tối đa 5 ngày mỗi lần gọi, ngày định dạng `YYYY/MM/DD`. Mọi trường trả về là chuỗi như server gửi (`Ratio` và các ngày không được parse); trường trống/null là `""`.

```go
// Hôm nay, tất cả mã
actions, err := data.MarketData.GetCorporateActions()

// Một mã, tiếng Anh
actions, err = data.MarketData.GetCorporateActions(
    market.WithCorporateActionsSymbol("SSI"),
    market.WithCorporateActionsLanguage("en"), // "vn" (mặc định) hoặc "en"
)

// Khoảng ngày tự chọn (tối đa 5 ngày)
hist, err := data.MarketData.GetCorporateActionsHistorical("2026/10/19", "2026/10/24")

for _, a := range hist {
    fmt.Printf("%s %s: ex-right=%s record=%s ratio=%s\n", a.Symbol, a.EventTitle, a.ExrightDate, a.RecordDate, a.Ratio)
}
```

---

## 4. Danh mục đầu tư

`Trading` client cung cấp thông tin danh mục đầu tư qua `trading.Portfolio`. Yêu cầu OTP.

```go
auth := ssi.NewAuth(config)
defer auth.Close()

if _, err := auth.Authenticate("222222"); err != nil {
    log.Fatal(err)
}

t := ssi.NewTrading(auth)
```

### 4.1. Số dư tài khoản

```go
balance, err := t.Portfolio.GetEquityBalance("1234561")
derBalance, err := t.Portfolio.GetDerivativeBalance("1234568")
```

Với tài khoản cơ sở, server hiện gửi `interestLoan`, `overdueFeeLoan`, `advancedCashT0`, `advancedCashT1` và `dividend` là `null` (hoặc bỏ trống) vì nguồn tiền không có giá trị tương ứng. Các trường `float64` đó vẫn đọc ra `0`, nhìn giống một giá trị 0 thật. Dùng cờ để phân biệt: `balance.HasInterestLoan`, `HasOverdueFeeLoan`, `HasAdvanceCashT0`, `HasAdvanceCashT1`, `HasDividend` chỉ `true` khi response đó thật sự có số. Cờ tính theo từng response, không theo loại tài khoản; kiểu và giá trị mặc định không đổi.

### 4.2. Vị thế (Positions)

```go
positions, err := t.Portfolio.GetEquityPositions("1234561")
derPositions, err := t.Portfolio.GetDerivativePositions("1234568")
openPos, err := t.Portfolio.GetOpenDerivativePositions("1234568")
closedPos, err := t.Portfolio.GetClosedDerivativePositions("1234568")

// Tuỳ chọn querySummary (mặc định true); hàm cũ không đổi chữ ký
positions, err = t.Portfolio.GetEquityPositionsWithOptions("1234561", portfolio.WithQuerySummary(false))
```

Biến thể `...WithOptions`: `GetEquityPositionsWithOptions`, `GetDerivativePositionsWithOptions`, `GetOpenDerivativePositionsWithOptions`, `GetClosedDerivativePositionsWithOptions` (import `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/portfolio`). Giá trị được truyền thẳng cho server; SDK không diễn giải `querySummary=false`.

### 4.3. Sổ lệnh (Order Book)

```go
orders, err := t.Portfolio.GetTodayOrders("1234561")
orders, err := t.Portfolio.GetHistoricalOrders("1234561", "2026/01/01", "2026/01/31")

// Lọc theo mã / trạng thái (không gửi khi bỏ trống, giá trị truyền thẳng cho server)
orders, err = t.Portfolio.GetTodayOrdersWithOptions("1234561", portfolio.WithSymbol("SSI"), portfolio.WithOrderStatus("FF"))
orders, err = t.Portfolio.GetHistoricalOrdersWithOptions("1234561", "2026/01/01", "2026/01/31", portfolio.WithSymbol("SSI"))
```

`GetHistoricalOrders*` bắt buộc `fromDate`/`toDate` nhưng chưa kiểm tra định dạng/khoảng ngày tại SDK (server trả 400004/400009 nếu sai).

### 4.4. PPMMR (Purchasing Power / Margin Maintenance Ratio)

```go
ppmmr, err := t.Portfolio.GetEquityPPMMR("1234561")
derPPMMR, err := t.Portfolio.GetDerivativePPMMR("1234568")
```

---

## 5. Giao dịch

`Trading` client cung cấp khả năng đặt, sửa và huỷ lệnh qua `trading.Trading`. Yêu cầu OTP.

```go
auth := ssi.NewAuth(config)
defer auth.Close()

if _, err := auth.Authenticate("222222"); err != nil {
    log.Fatal(err)
}

t := ssi.NewTrading(auth)
```

### 5.1. Đặt lệnh

```go
import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading"

result, err := t.Trading.PlaceLimitOrder("1234561", "SSI", trading.OrderSideBuy, 100, 66000)
result, err := t.Trading.PlaceMarketOrder("1234561", "SSI", trading.OrderSideBuy, 100)
result, err := t.Trading.PlaceATOOrder("1234561", "SSI", trading.OrderSideBuy, 100)
result, err := t.Trading.PlaceATCOrder("1234561", "SSI", trading.OrderSideSell, 100)
result, err := t.Trading.PlaceOrder("1234561", "SSI", trading.OrderSideBuy, 100, 66000, trading.OrderTypeLO)

// Idempotency key do bạn kiểm soát (tối đa 20 ký tự); bỏ trống thì SDK tự sinh một key riêng cho mỗi lệnh
result, err := t.Trading.PlaceLimitOrder("1234561", "SSI", trading.OrderSideBuy, 100, 66000,
    trading.WithClientRequestID("my-order-001"))
```

Giá là `float64` và được gửi dạng chuỗi thập phân thường. `LO`/`PLO` với giá `<= 0`, số lượng không dương, hoặc thiếu `PrivateKey` đều bị từ chối ngay tại SDK (`*fc.ValidationError`), không gửi lên server.

### 5.2. Sửa lệnh

```go
result, err := t.Trading.ModifyOrderPrice("1234561", "REQ123", 68000)
result, err := t.Trading.ModifyOrderPriceByOrderID("1234561", "ORD123", 68000)
result, err := t.Trading.ModifyOrderQuantity("1234561", "REQ123", 200)
result, err := t.Trading.ModifyOrderQuantityByOrderID("1234561", "ORD123", 200)
```

### 5.3. Huỷ lệnh

```go
result, err := t.Trading.CancelOrder("1234561", "REQ123")
result, err := t.Trading.CancelOrderByOrderID("1234561", "ORD123")
```

### 5.4. Sức mua/bán tối đa

```go
price := 66000.0
maxBS, err := t.Trading.GetMaxBuySell("1234561", "SSI", &price)
maxBS, err := t.Trading.GetMaxBuySellAtMarketPrice("1234561", "SSI")
```

### 5.5. Lệnh điều kiện (Flexible Conditional Orders - FCO)

SDK hỗ trợ 7 loại lệnh điều kiện linh hoạt FCO, tra cứu danh sách lệnh FCO, nhật ký sổ lệnh FCO và hủy lệnh FCO:

```go
import (
    "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/util"
    "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading"
)

accountNo := "1234561"
fromDate := util.BeginningOfDay() // "YYYY/MM/DD 00:00:00"
toDate := util.EndOfDay()         // "YYYY/MM/DD 23:59:59"

// 1. Đặt lệnh GTD (Good Till Date)
gtd, err := t.Trading.PlaceFcoGtd(
    accountNo, "SSI", trading.OrderSideBuy, 100, 25000, 500, fromDate, toDate,
)

// 2. Đặt lệnh Stop Market
stop, err := t.Trading.PlaceFcoStop(
    accountNo, "SSI", trading.OrderSideSell, 100, 24000, trading.FCOOperatorLesserOrEqual, fromDate, toDate,
)

// 3. Đặt lệnh Stop Limit
stopLimit, err := t.Trading.PlaceFcoStopLimit(
    accountNo, "SSI", trading.OrderSideBuy, 100, 25500, 500, 25000, trading.FCOOperatorGreaterOrEqual, fromDate, toDate,
)

// 4. Đặt lệnh Trailing Stop
trailing, err := t.Trading.PlaceFcoTrailingStop(
    accountNo, "SSI", trading.OrderSideBuy, 100, 26000, 1000, fromDate, toDate,
)

// 5. Đặt lệnh Trailing Stop Limit
trailingLimit, err := t.Trading.PlaceFcoTrailingStopLimit(
    accountNo, "SSI", trading.OrderSideBuy, 100, 26000, 1000, 500, fromDate, toDate,
)

// 6. Đặt lệnh OCO (One-Cancels-the-Other)
oco, err := t.Trading.PlaceFcoOco(
    accountNo, "SSI", trading.OrderSideSell, 100, 30000, 24000, trading.OrderTypeMTL, trading.OrderTypeMTL, 500, 500, fromDate, toDate,
)

// 7. Đặt lệnh Bull Bear
bullBear, err := t.Trading.PlaceFcoBullBear(
    accountNo, "SSI", trading.OrderSideBuy, 1000, 100.5, 10, 30, 20, 30, 10, 0.1, 0, fromDate, toDate,
)

// 8. Tra cứu danh sách lệnh FCO
fcoList, err := t.Trading.GetFcoByAccountNo(accountNo, 1, 10)

// 9. Hủy lệnh FCO
cancelRes, err := t.Trading.CancelFco(gtd.FCOID)

// 10. Lệnh điều kiện có thể yêu cầu mã OTP: truyền qua option
gtd, err = t.Trading.PlaceFcoGtd(
    accountNo, "SSI", trading.OrderSideBuy, 100, 25000, 500, fromDate, toDate, trading.WithOTPCode("123456"),
)
cancelRes, err = t.Trading.CancelFco(gtd.FCOID, trading.WithOTPCode("123456"))

// 11. Lịch sử chuyển trạng thái của một lệnh FCO
history, err := t.Trading.GetFcoStatusHistory(gtd.FCOID)
```

Khi đặt FCO, ngày phải ở dạng `YYYY/MM/DD HH:MM:SS`, `from <= to` và khoảng tối đa 31 ngày (kiểm tra tại SDK).

Ngược lại, tra cứu theo ngày (`GetFcoByDate` qua REST, `ListFCO` qua Trading WebSocket) chỉ nhận **ngày** `yyyy/MM/dd`, không có giờ: `FromDate`/`ToDate` có giờ (`2026/12/01 00:00:00`) trả `*fc.ValidationError` ngay, không gửi gì (SDK không tự cắt giờ). Để trống một đầu = không lọc đầu đó. Năm `0000` bị từ chối ở mọi hàm kiểm tra ngày. Thông điệp lỗi ngày chỉ hiện tối đa 32 ký tự của giá trị bạn truyền, ký tự ngoài ASCII in được hiện là `?`.

`FCOInfo.ClientID`, `FCOCancelResponse.Username` và `stream.FCOOrderUpdateMessage.Username` là định danh người dùng (server gửi trong `username`): không in ra bằng `%v`/`%+v`/`%#v`/`%s` và không nên ghi log.

| Method | Mô tả |
|--------|-------|
| `PlaceFcoGtd(...)` | Đặt lệnh GTD (Good Till Date) |
| `PlaceFcoStop(...)` | Đặt lệnh Stop Market |
| `PlaceFcoStopLimit(...)` | Đặt lệnh Stop Limit |
| `PlaceFcoTrailingStop(...)` | Đặt lệnh Trailing Stop Market |
| `PlaceFcoTrailingStopLimit(...)` | Đặt lệnh Trailing Stop Limit |
| `PlaceFcoOco(...)` | Đặt lệnh OCO (One Cancels the Other) |
| `PlaceFcoBullBear(...)` | Đặt lệnh Bull Bear |
| `CancelFco(fcoID)` | Hủy lệnh FCO theo `fcoID` |
| `GetFcoByAccountNo(...)` | Tra cứu danh sách FCO theo tài khoản |
| `GetFcoBySymbol(...)` | Tra cứu FCO lọc theo mã chứng khoán |
| `GetFcoByStatus(...)` | Tra cứu FCO lọc theo trạng thái |
| `GetFcoByDate(...)` | Tra cứu FCO lọc theo khoảng ngày |
| `GetFcoById(...)` | Lấy thông tin 1 lệnh FCO theo ID |
| `GetFcoOrderBook(...)` | Lấy lịch sử thực thi (Order Book) của FCO |


---

## 6. Streaming realtime

`Stream` client kết nối WebSocket qua `s.Streaming`. Yêu cầu OTP và gọi `Connect()` trước khi subscribe.

```go
auth := ssi.NewAuth(config)
defer auth.Close()

if _, err := auth.Authenticate("222222"); err != nil {
    log.Fatal(err)
}

s := ssi.NewStream(auth)
defer s.Disconnect()

if err := s.Connect(); err != nil {
    log.Fatal(err)
}
```

### 6.1. Thiết lập callback

```go
import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/stream"

s.Streaming.SetOnData(func(msg interface{}) {
    switch m := msg.(type) {
    case *stream.TradeMessage:
        fmt.Printf("[TRADE] %s | Price: %.0f | Qty: %d\n", m.Symbol, m.Price, m.Quantity)
    case *stream.IntervalMessage:
        fmt.Printf("[INTERVAL] %s | Open: %.0f | Close: %.0f | Vol: %d\n", m.Symbol, m.Open, m.Close, m.Volume)
    case *stream.QuoteMessage:
        fmt.Printf("[QUOTE] %s | Bids: %v | Asks: %v\n", m.Symbol, m.BidPrices, m.AskPrices)
    case *stream.ForeignRoomMessage:
        fmt.Printf("[ROOM]  %s | BuyQty: %d | SellQty: %d\n", m.Symbol, m.BuyQuantity, m.SellQuantity)
    }
})

s.Streaming.SetOnTrading(func(msg interface{}) {
    switch m := msg.(type) {
    case *stream.OrderStatusMessage:
        fmt.Printf("[ORDER] %s %s | Status: %s\n", m.Symbol, m.Side, m.Status)
    case *stream.FCOOrderUpdateMessage:
        fmt.Printf("[FCO ORDER] %s | ProcessStatus: %s\n", m.Symbol, m.ProcessStatus)
    case *stream.PortfolioMessage:
        fmt.Printf("[PORTFOLIO] %s | Net: %d\n", m.Symbol, m.Net)
    }
})

s.Streaming.SetOnHeartbeat(func(msg *stream.HeartbeatMessage) {
    fmt.Printf("[HEARTBEAT] %v\n", msg)
})
```

**Message types qua `SetOnData`:** `*stream.TradeMessage`, `*stream.IntervalMessage`, `*stream.QuoteMessage`, `*stream.ForeignRoomMessage`, `*stream.MarketStatusMessage`, `*stream.MarketFlagMessage`, `*stream.MarketDataMessage`, `*stream.IndexTickMessage`, `*stream.IndexSummaryMessage`, `*stream.PutMessage`, `*stream.OddLotMessage`. Frame không nhận ra được trả nguyên dạng `map[string]interface{}`.

**Message types qua `SetOnTrading`:** `*stream.OrderStatusMessage`, `*stream.OrderMatchMessage`, `*stream.PortfolioMessage`, `*stream.FCOOrderUpdateMessage`.

Số liệu tuỳ chọn là con trỏ (`nil` khi server không gửi), ví dụ `TradeMessage.Open`, `PortfolioMessage.MarketPrice`. Giá chữ (ATO/ATC/MP) nằm ở `OrderStatusMessage.PriceText`, `Price` là 0.

**Callback có kiểu riêng** (nhận cùng message với `SetOnData`/`SetOnTrading`, không cần type switch):

| Setter | Message |
|--------|---------|
| `SetOnMarketFlag` | `*stream.MarketFlagMessage` (phiên ATO/LO/ATC...) |
| `SetOnIndexSummary` | `*stream.IndexSummaryMessage` |
| `SetOnOrder` | `*stream.OrderStatusMessage` (lệnh đổi trạng thái) |
| `SetOnOrderMatch` | `*stream.OrderMatchMessage` (lệnh khớp) |
| `SetOnPortfolio` | `*stream.PortfolioMessage` |
| `SetOnConnection` | `transport.ConnectionEvent` (`State`: connected / reconnected / disconnected / failed) |
| `SetOnClose` | `transport.CloseInfo` (`Code`, `Reason`): server đóng kết nối, xem bên dưới |

```go
s.Streaming.SetOnOrder(func(m *stream.OrderStatusMessage) { fmt.Println(m.Symbol, m.Status) })
s.Streaming.SetOnConnection(func(e transport.ConnectionEvent) { log.Println("ws:", e.State, e.ReconnectCount) })

s.Streaming.IsConnected()     // bool
s.Streaming.ReconnectCount()  // số lần mở lại socket
s.Streaming.LastError()       // lỗi làm kết nối dừng hẳn (nil khi bình thường)

// Mã đóng WebSocket (transport.CloseInfo); cùng cách dùng cho tradingws.Client / tradingws.Service
s.Streaming.SetOnClose(func(i transport.CloseInfo) { log.Printf("closed: %d %s", i.Code, i.Reason) })
last := s.Streaming.LastCloseInfo() // *transport.CloseInfo, nil trước lần đóng đầu tiên
```

`SetOnClose` được gọi một lần mỗi khi **server** kết thúc kết nối. `i.Code` là mã đóng: `1006` khi socket đứt mà không có close frame, `1005` khi close frame không kèm status. `i.Reason` là chữ ngắn của server đã được làm sạch (bỏ ký tự điều khiển, tối đa 120 ký tự/123 byte), chỉ để tham khảo, đừng parse. `LastCloseInfo()` trả bản sao, reset khi `Connect` lại và giữ qua auto-reconnect. Callback **không** được gọi khi bạn tự `Disconnect`/`Close`, và **không** được gọi khi server từ chối lúc bắt tay (HTTP 403, hoặc frame `{"code":403}` rồi close 1008) vì SDK tự đóng socket; khi đó lỗi bạn nhận là `*fc.ForbiddenError` (stream; chỉ sau khi SDK đã refresh token một lần mà 403 vẫn còn) / `*fc.TradingWSError`. Panic trong callback được SDK bắt lại. Log: 1000/1001 ở mức INFO, mã khác ở mức WARN (chỉ code và reason ngắn). Lệnh Trading WebSocket đang chờ khi server đóng socket nhận `*fc.WebSocketError` có thêm `(code 1008, reason "...")` trong thông điệp.

**Tự kết nối lại:** `Connect()` trả về sau lần kết nối đầu tiên, sau đó SDK giám sát socket: backoff luỹ thừa có giới hạn + jitter, token mới mỗi lần kết nối, kết nối lại chủ động trước khi token hết hạn (hai lần refresh chủ động liên tiếp cách nhau tối thiểu 30 giây, `fc.WSTokenRefreshMinIntervalMs`), tôn trọng frame từ chối `{"code","msg"}` (401/403 refresh một lần; 429 chờ tối thiểu 30 giây), tự subscribe lại, và luôn đóng socket cũ trước khi mở socket mới. Tắt bằng `config.AutoReconnect = false`. Khi `State == "failed"` (ví dụ cần OTP mới) sẽ không kết nối lại.

Sau khi kết nối lại, SDK chỉ subscribe lại những gì còn đang subscribe: `unsubscribe` không có topic xoá cả channel, channel/topic chỉ khác hoa/thường được gộp, và tối đa 100 topic được gửi lại (giới hạn mỗi kết nối trong code server; có một dòng log, chỉ có số đếm, khi nhớ nhiều hơn). Server **không resume/replay**: tin phát trong lúc mất kết nối sẽ mất, chỉ subscription được khôi phục. Trading WebSocket (`tradingws`) không tự kết nối lại: tạo lại kết nối và subscribe lại. Khi server trả ack `status: ok` nhưng từ chối một phần (`Invalid`, `Denied`, `Rejected (subscription limit reached)`), SDK ghi một dòng log chỉ có danh mục và số đếm, không có tên topic; không có event/callback mới.

**Topic được kiểm tra trước khi gửi** (sai -> `*fc.ValidationError`, thông điệp không lặp lại filter); mã chỉ số/mã chứng khoán được viết hoa; khung interval chỉ nhận `tick`/`1m`/`5m`; yêu cầu subscribe dài được tách thành nhiều frame (SDK tách ở khoảng 4000 byte để phòng xa; code server `FastConnect.Stream` không áp giới hạn frame, 4096 chỉ là buffer đọc).

### 6.2. Subscribe dữ liệu thị trường

```go
s.Streaming.SubscribeSymbol([]string{"SSI", "HPG", "VIC"}, nil)
s.Streaming.SubscribeSymbolTrade([]string{"SSI"}, nil)
s.Streaming.SubscribeSymbolQuote([]string{"SSI"}, nil)
s.Streaming.SubscribeSymbolRoom([]string{"SSI"}, nil)
s.Streaming.SubscribeSymbolPutThrough([]string{"SSI"}, nil)
s.Streaming.SubscribeSymbolOddLot([]string{"SSI"}, nil)

import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market"
s.Streaming.SubscribeBoard([]market.Board{market.BoardHOSE, market.BoardHNX}, nil) // trade/quote/room.<sàn>@*
s.Streaming.SubscribeIndex([]string{"VNINDEX", "VN30"}, nil)                       // trade/quote/room.<chỉ số>@*

s.Streaming.SubscribeMarketFlag(nil)                                       // cờ phiên: market.flag
s.Streaming.SubscribeMarket([]string{"SSI"}, nil)                          // master data (trần/sàn/tham chiếu)
s.Streaming.SubscribeIndexTrade([]string{"VN30"}, "", nil)                 // tick của chính chỉ số ("1m"/"5m" -> nến)
s.Streaming.SubscribeIndexSummary([]string{"VN30"}, nil)                   // indexsummary.<code>
s.Streaming.SubscribeSymbolOhlcv([]string{"SSI"}, market.TimeframeMinute1, nil)
```

`SubscribeBoard`/`SubscribeIndex` gửi `trade.<mã>@*` (+ `quote`, `room`): server chỉ rải sàn/rổ chỉ số ra các mã thành phần khi có `@*`.
Dạng `A-B` trong filter là **danh sách mã nối bằng `-`**, không phải khoảng theo bảng chữ cái: `trade.ACB-SSI-HPG@tick` subscribe ACB, SSI và HPG. Một danh sách tối đa 100 mã khác nhau (không phân biệt hoa/thường), mỗi mã 1-64 ký tự chữ/số/`_`, và mỗi mã tính là một subscription của kết nối (code server mặc định tối đa 100 mỗi kết nối; giá trị đang chạy chưa xác nhận). Danh sách không dùng được với `@*` (dùng một mã chỉ số/sàn: `trade.VN30@*`). Với `order`/`portfolio`, filter là `*` hoặc đúng một khoá tài khoản (chữ/số/`_`/`-`), không bao giờ tách theo `-`. Nến `trade.index` (`@1m`, `@5m`) nhận danh sách chỉ số cụ thể, vẫn từ chối `*`. Danh sách có dấu phẩy `VNM,FPT` trong một topic bị `ValidationError` vì server không tách dấu phẩy; `BuildTopics` vẫn sinh một topic cho mỗi mã.

Có alias dễ đọc hơn: `SubscribeIndexTicks`, `SubscribeMasterData`, `SubscribeSessionFlag`, `SubscribeOrders`, `SubscribeTrades`, `SubscribeQuotes`, `SubscribeForeignRoom`, `SubscribePutThrough`, `SubscribeOddLot`, `SubscribeCandles`, `SubscribeExchangeTrades`, `SubscribeIndexConstituents`, `SubscribePositions` (đều có `Unsubscribe...` tương ứng).

### 6.3. Unsubscribe

```go
s.Streaming.UnsubscribeSymbol([]string{"SSI"})
s.Streaming.UnsubscribeSymbolTrade([]string{"SSI"})
s.Streaming.UnsubscribeBoard([]market.Board{market.BoardHOSE})
s.Streaming.UnsubscribeIndex([]string{"VNINDEX"})
s.Streaming.UnsubscribeOrderStatus("1234561")
s.Streaming.UnsubscribePortfolio("1234561")

subs, err := s.Streaming.ListSubscription(5000) // hỏi server đang subscribe gì (mili-giây)
left, err := s.Streaming.UnsubscribeAll()                  // bỏ tất cả
```

### 6.4. Subscribe giao dịch (order status & portfolio)

```go
s.Streaming.SubscribeOrderStatus("", nil)           // tất cả tài khoản ("" = "*")
s.Streaming.SubscribeOrderStatus("1234561", nil)     // tài khoản cụ thể (được kiểm tra định dạng)
s.Streaming.SubscribePortfolio("", nil)
```

Thay đổi của lệnh điều kiện (FCO) đến qua cùng topic `order.<account>` dưới dạng `*stream.FCOOrderUpdateMessage`; không còn `SubscribeFcoOrderStatus`.

### 6.5. Heartbeat & Wait

```go
s.Streaming.Ping(nil, nil)               // ping một lần
every := 20000 // mili-giây
s.Streaming.Ping(nil, &every)            // ping định kỳ (dừng khi Disconnect)

s.Wait(nil)                              // chờ vô thời hạn
timeout := 30000 // mili-giây
s.Wait(&timeout)                         // chờ 30 giây
```

### 6.6. Ví dụ streaming hoàn chỉnh

```go
package main

import (
    "fmt"
    "log"
    "time"

    "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"
    "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/stream"
)

func main() {
    config := ssi.NewConfig("YOUR_CLIENT_ID")
    config.APIKey     = "YOUR_API_KEY"
    config.APISecret  = "YOUR_API_SECRET"
    config.PrivateKey = "YOUR_PRIVATE_KEY"

    auth := ssi.NewAuth(config)
    defer auth.Close()

    if _, err := auth.Authenticate("222222"); err != nil {
        log.Fatal(err)
    }

    s := ssi.NewStream(auth)
    defer s.Disconnect()

    s.Streaming.SetOnData(func(msg interface{}) {
        switch m := msg.(type) {
        case *stream.TradeMessage:
            fmt.Printf("[TRADE] %s | %.0f | %d\n", m.Symbol, m.Price, m.Quantity)
        case *stream.QuoteMessage:
            fmt.Printf("[QUOTE] %s\n", m.Symbol)
        }
    })

    s.Streaming.SetOnTrading(func(msg interface{}) {
        fmt.Printf("[TRADING] %v\n", msg)
    })

    if err := s.Connect(); err != nil {
        log.Fatal(err)
    }

    s.Streaming.SubscribeSymbol([]string{"SSI", "HPG"}, nil)
    s.Streaming.SubscribeOrderStatus("", nil)

    timeout := 30000 // mili-giây
    s.Wait(&timeout)
}
```

---

## 7. Xử lý lỗi

| Error Type | Mô tả |
|------------|-------|
| `*fc.SSIError` | Base error cho tất cả lỗi SDK |
| `*fc.AuthenticationError` | Xác thực thất bại (sai credentials, token hết hạn, HTTP 401) |
| `*fc.ForbiddenError` | HTTP 403 (token hợp lệ nhưng thiếu scope, mã `403100`; hoặc handshake/frame `{"code":403}` của stream, chỉ khi 403 vẫn còn sau một lần SDK refresh token và thử lại). Nhúng `AuthenticationError` |
| `*fc.APIError` | API trả về lỗi — có thêm `StatusCode`, `ResponseBody` |
| `*fc.WebSocketError` | Lỗi kết nối hoặc giao tiếp WebSocket |
| `*fc.ValidationError` | Lỗi validate input |
| `*fc.RateLimitError` | Vượt quá giới hạn request — có thêm `RetryAfterMs` (mili-giây), `Limit`, `Remaining`, `Reset` (giữ nguyên số của server) |
| `*fc.SmartOTPPendingError` | Smart OTP chưa được approve (HTTP 202 + 401114); poll lại cùng `transactionId` |
| `*fc.SmartOTPRejectedError` | Smart OTP bị từ chối/hết hạn (401113/401115/401116) |
| `*fc.ReauthenticationRequiredError` | Không refresh được; token đã bị xoá, cần OTP mới |
| `*fc.DuplicateRequestError` | HTTP 409: `clientRequestId`/`batchRequestId` đã dùng. SDK không tự gửi lại với id khác vì lệnh gốc có thể vẫn còn hiệu lực |
| `*fc.TradingWSError` | Lỗi từ Trading WebSocket (`Status`, `ErrorCode`, `ServerMessage`) |

Các lỗi con unwrap về lỗi cha, nên `errors.As` hoạt động cho cả hai (ví dụ `SmartOTPPendingError` cũng là `AuthenticationError`).

**Đổi ở 3.4.2: 403 là `*fc.ForbiddenError`.** Trước đây HTTP 403 (và frame `{"code":403}` của stream, khi đó còn báo nhầm status 401) trả `*fc.AuthenticationError`. Nay là `*fc.ForbiddenError` (với stream, chỉ sau khi SDK đã refresh token một lần mà 403 vẫn còn); `errors.As(err, &authErr)` với `*fc.AuthenticationError` vẫn khớp (`StatusCode` 403), nhưng type assertion trực tiếp (`err.(*fc.AuthenticationError)`) và `case *fc.AuthenticationError:` trong type switch thì không khớp 403 nữa: hãy chuyển sang `errors.As`. Kiểm `*fc.ForbiddenError` trước `*fc.AuthenticationError` để phân biệt thiếu scope với token sai/hết hạn:

```go
var forbidden *fc.ForbiddenError
var authErr *fc.AuthenticationError
switch {
case errors.As(err, &forbidden): // token hợp lệ nhưng thiếu scope: không cần xác thực lại
case errors.As(err, &authErr):   // 401: xác thực lại
}
```

403 mang mã 401113/401115/401116 vẫn là `*fc.SmartOTPRejectedError`. Trading WebSocket không đổi: vẫn `*fc.TradingWSError` với `Status` 403.

Hàm danh sách của market data trả `*fc.APIError` khi response là object có `code` khác 200/204 (kể cả khi có kèm `data`). `ValidateMaxGetRetries(n)` và `ValidateAcceptLanguage(tag)` kiểm giá trị cấu hình sớm; giá trị sai trả `*fc.ValidationError` ở lần gọi REST đầu tiên.

**Mã lỗi mới trong `ServerErrorCode`:** `ErrRefreshTokenWrongType` (401106), `ErrRefreshTokenMissingJTI` (401107), `ErrRefreshTokenMissingKeyID` (401108), `ErrRequestCancelled` (499), `ErrTokenClientIDMismatch` (500100), `ErrTokenScopesClaimMissing` (500101); `IsKnown()` và `LookupServerErrorCode` nay trả `true` cho 6 mã này (35 mã). Tên đặt theo `msg` của server, nghĩa chưa được server team xác nhận và có thể khác nhau giữa Data/Trading API: phân nhánh theo mã **và** API, không chỉ theo tên. Bốn cặp hằng dùng chung một số nên không phân biệt được: `ErrOTPSendFailed`/`ErrSymbolRequired` (400104), `ErrInvalidAPICredential`/`ErrTokenWithoutOTP` (401105), `ErrPushApprovalPending`/`ErrSmartOTPPending` (401114), `ErrSignatureMismatch`/`ErrSignatureInvalid` (401013).

`APIError.Code` là mã lỗi của server (HTTP status nằm ở `StatusCode`). Thông điệp lỗi không chứa body gốc, URL hay token.

```go
import (
    "errors"

    fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
)

if err != nil {
    var (
        rl  *fc.RateLimitError
        re  *fc.ReauthenticationRequiredError
        dup *fc.DuplicateRequestError
        api *fc.APIError
        val *fc.ValidationError
    )
    switch {
    case errors.As(err, &re):
        log.Println("Cần OTP mới")
    case errors.As(err, &rl):
        if rl.RetryAfterMs != nil {
            log.Printf("Rate limited, retry sau %d ms", *rl.RetryAfterMs)
        } else {
            log.Println("Rate limited")
        }
    case errors.As(err, &dup):
        log.Println("Request id đã dùng — kiểm tra lệnh trước khi gửi lại")
    case errors.As(err, &api):
        log.Printf("API error %d (code %s): %s", api.StatusCode, api.Code, api.Message)
    case errors.As(err, &val):
        log.Printf("Validation: %s", val.Message)
    default:
        log.Printf("Unknown error: %v", err)
    }
}
```

Với lệnh: mọi `Place*Order` có idempotency key (`trading.WithClientRequestID("...")`, tự sinh nếu bỏ trống). `POST`/`PUT`/`DELETE` không bao giờ được replay khi gặp `429` hoặc timeout. Giá được gửi dạng chuỗi thập phân thường (không có số mũ); lệnh `LO`/`PLO` với giá `<= 0` bị từ chối ngay tại SDK.

---

## 8. Cấu hình nâng cao

```go
config.Proxy              = "http://proxy.example.com:8080"
config.MaxRetries         = 3
config.RetryDelayMs       = 1000
config.RateLimitPerSecond = 5
config.MaxBatchOrders     = 20
config.TradingAPIDomain   = "https://api.ssi.com.vn"
```

SDK tự theo header rate-limit của server: `X-RateLimit-Limit` hạ tốc độ gửi (không bao giờ vượt `RateLimitPerSecond`), `X-RateLimit-Remaining: 0` nghỉ 1 giây, `429` trên `GET` được chờ (`Retry-After`, tối đa 30 giây, 3 lần) trước khi trả `RateLimitError`.

### Retry `GET` (mặc định BẬT từ 3.4.2)

```go
import (
    fc "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"     // ValidateMaxGetRetries
    "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/ssi"    // NewConfig
)

config := ssi.NewConfig("YOUR_CLIENT_ID") // MaxGetRetries = 3
config.MaxGetRetries = 0                  // tắt hẳn retry GET (kể cả retry timeout)
if err := fc.ValidateMaxGetRetries(config.MaxGetRetries); err != nil { /* 0..10 */ }
```

- `GET` (và `HEAD`) được thử lại tối đa `MaxGetRetries` lần (mặc định 3, tức tối đa 4 lần gọi) khi HTTP 502/503/504, lỗi kết nối không có phản hồi (không tính lỗi TLS/chứng chỉ) và timeout. Ba nguyên nhân dùng chung một ngân sách; `0` tắt tất cả, kể cả retry timeout. Giá trị ngoài 0-10 trả `*fc.ValidationError` ở lần gọi REST đầu tiên.
- Mặc định 3 do `NewConfig` đặt. `Config` dựng bằng struct literal không qua `NewConfig` có `MaxGetRetries = 0`, tức là **tắt**.
- `MaxRetries` (mặc định 5) vẫn kẹp retry timeout: một `GET` timeout nay được thử lại tối đa 3 lần (trước là 5). Mỗi lần chờ trước retry timeout là `RetryDelayMs` x 2^(n-1), không jitter, nhưng tối đa 5 giây (trước đây không có trần).
- Chờ trước retry 5xx/lỗi kết nối: 0,5 giây x 2^(n-1) cộng jitter 0-25%, tối đa 5 giây mỗi lần; tổng thời gian chờ của một request tối đa 15 giây (chưa tính thời gian của chính các lần gọi, mỗi lần tối đa `TimeoutMs`). Ứng dụng cần timeout tổng ngắn nên dùng `context` hoặc đặt `MaxGetRetries = 0`.
- `Retry-After` trên 502/503/504 chỉ được dùng khi là số giây nguyên hoặc ngày HTTP trong tương lai, kẹp tối đa 10 giây; giá trị rỗng, 0, âm, thập phân, đã qua hoặc lớn hơn 1 ngày bị bỏ qua.
- Không bao giờ retry: `POST`/`PUT`/`DELETE`/`PATCH` (lệnh, chuyển tiền, xác thực, OTP), 4xx, 500, 429 (có cơ chế chờ riêng), và lời gọi đã bị huỷ `context`. Mỗi lần retry tạo request mới với token hiện hành, đi qua rate limiter, không refresh token. Hết ngân sách thì bạn nhận đúng lỗi của lần thử cuối.
- Mỗi lần retry ghi một dòng log INFO dạng `GET retry 1/3 after HTTP 503: waiting 500 ms` (không có URL, query, header hay token).
- `transport.Request.Retry` là field công khai của gói `transport`, SDK không dùng: `Retry=false` trên `GET` tắt mọi retry; `Retry=true` trên `POST`/`PUT` vẫn replay **timeout** như trước (không bao giờ replay 5xx hay lỗi kết nối), nay chịu trần 5 giây/lần và 15 giây tổng.

### `Accept-Language` (tuỳ chọn)

```go
config.AcceptLanguage = "vi" // mặc định "" = không gửi header
```

Một language tag duy nhất (`vi`, `en`, `en-US`; chữ/số/`-`, tối đa 35 ký tự). Server trả tiếng Việt khi có `vi`, nếu không thì tiếng Anh; 403 thiếu scope và 429 luôn tiếng Anh. Giá trị khác (khoảng trắng, ký tự điều khiển, `,`, `;`, `_`, `*`, ký tự ngoài ASCII) trả `*fc.ValidationError` ở lần gọi REST đầu tiên, thông điệp không chứa giá trị. Chỉ áp cho REST, không gửi trên stream/Trading WebSocket.

### Log

Đặt `LogLevel` là `DEBUG`, `INFO` (mặc định), `WARN` (hoặc `WARNING`) hoặc `ERROR`. SDK ghi qua logger nội bộ ra stderr và không nhận logger tuỳ chỉnh từ người dùng, nên không có gì để hiện thực. Mức `WARN` nằm giữa INFO và ERROR: đóng WebSocket với mã khác 1000/1001 (ví dụ 1006 khi mạng đứt) được ghi ở mức WARN; với `LogLevel = "ERROR"` các dòng này bị ẩn. Giá trị `"WARN"` trước đây rơi về INFO, nay là mức thật.

#### Log DEBUG request/response

**Cảnh báo: log DEBUG chứa dữ liệu nghiệp vụ như nội dung lệnh và số dư dù các bí mật đã được che; không bật DEBUG ở production, và coi log DEBUG là dữ liệu nhạy cảm.** (DEBUG logs contain business data such as order contents and balances even though secrets are masked; do not enable DEBUG in production, and treat DEBUG logs as sensitive.)

- **Cách bật:** `config.LogLevel = "DEBUG"` (không phân biệt hoa thường). Mức log áp cho cả tiến trình, dòng log ra stderr. Ở mức khác (mặc định INFO) không in thêm gì và không tốn chi phí che dữ liệu. Chỉ áp cho REST, không áp cho WebSocket.
- **Mỗi lần gửi HTTP in 2 dòng:** dòng request `-->` (trước khi gửi) và dòng response `<--` (sau khi đọc xong body). Các trường theo thứ tự: `METHOD`, đường dẫn (không có query), `query="..."` (đã giải mã URL và che; `-` nếu rỗng), `headers={...}`, `body=...` (`-` nếu rỗng), `size=<byte>`; dòng response thêm `status=<mã> ms=<thời gian>`. Không có trường mã trace riêng: mã request/trace do server gửi hiện trong header của response khi là một trong các header được hiện (`X-Request-Id`, `X-Correlation-Id`, `X-Trace-Id`, `Traceparent`, `Request-Id`, `X-Amzn-Requestid`, `X-Amzn-Trace-Id`). Lần gọi không có response in `<-- METHOD đường-dẫn error=<loại> ms=<thời gian>` với loại cố định (`canceled`, `TLS_verification_error`, `timeout`, `connection_error`, `read_error`), không bao giờ in nội dung lỗi. Lần gọi lại cùng một request (retry `GET`, chờ 429) thêm ` try=2`, ` try=3`... ở cuối dòng.
- **Ví dụ** (giá trị giả; mỗi dòng thật còn có tiền tố của logger, ví dụ `2026-12-09 19:00:00.123 DEBUG [ssi_sdk.transport.rest]: `. Tên header, tham số query và khóa của body dựng từ map Go được in theo thứ tự chữ cái; mọi request đều có `User-Agent`, request GET có thêm `Content-Type`):

```text
--> POST /api/v3/trading/order query=- headers={"Accept":"application/json","Authorization":"Bearer [redacted]","Content-Type":"application/json","User-Agent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36","X-Custom":"[redacted]"} body={"account":"***789","code":"[redacted]","price":70000,"quantity":100,"symbol":"VNM"} size=87
<-- POST /api/v3/trading/order status=200 ms=41 size=99 headers={"Content-Length":"99","Content-Type":"application/json","Date":"Wed, 09 Dec 2026 12:19:27 GMT","Set-Cookie":"[redacted]","X-Request-Id":"req-0001"} body={"code":200,"msg":"ok","data":{"orderId":"123456","accountNo":"***789","token":"[redacted]"}}
```

- **Tải file OHLC (nhiều request):** mọi request đều được in, gắn tag `[seg i/N]` (request liệt kê thứ i trong N request đã lập kế hoạch) và `[file k/M]` (file thứ k trong M file của đoạn đó; file đã có sẵn vẫn được đếm nhưng không sinh request). Khi phải xin link mới lúc thử lại, dòng mang cả hai tag, và `try=k` đếm số lần thử của một file. Bước liệt kê (`data/file`) in đầy đủ (đã che), mọi `dataLink` thành `"[redacted]"`. Bước tải (`data/download`) chỉ in metadata: không query, không header, không body, không link, không tên file, không nội dung; `size` là số byte đã ghi.

```text
--> [seg 1/1] GET /api/v3/data/file query="fromDate=2026/01/05&symbol=SSI&timeFrame=1m&toDate=2026/02/28" headers={"Accept":"application/json","Authorization":"Bearer [redacted]","Content-Type":"application/json","User-Agent":"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"} body=- size=0
<-- [seg 1/1] GET /api/v3/data/file status=200 ms=84 size=128 headers={"Content-Length":"128","Content-Type":"application/json","Date":"Wed, 09 Dec 2026 12:19:19 GMT"} body={"code":200,"msg":"OK","files":[{"date":"2026-01-05","dataLink":"[redacted]"}]}
--> [seg 1/1][file 1/1] GET /api/v3/data/download query=- headers={} body=- size=0
<-- [seg 1/1][file 1/1] GET /api/v3/data/download status=200 ms=412 size=1048576
```

- **Quy tắc che (thay bằng `[redacted]`):**
  - Header: chỉ các header trong allowlist hiện giá trị (`Content-Type`, `Content-Length`, `Content-Encoding`, `Accept`, `Accept-Language`, `Accept-Encoding`, `User-Agent`, `Retry-After`, `X-RateLimit-Limit`, `X-RateLimit-Remaining`, `Date`, `Cache-Control` và các header mã request/trace ở trên); header lạ chỉ hiện tên. `Authorization` và `Proxy-Authorization` in `Bearer [redacted]` (dạng khác: `[redacted]`).
  - Theo tên trường, trong JSON, query, đường dẫn và giá trị header (không phân biệt hoa thường, bỏ `_`, `-` và khoảng trắng, khớp theo chuỗi con nên đôi khi che dư): mật khẩu (password), secret, token (trừ `tokenType`), key (API key/secret), chữ ký (signature), OTP, PIN, session, authorization, cookie, `dataLink`, mã giao dịch (transaction id), credential, `clientId`, `deviceId`, `username` và các trường định danh/số giấy tờ của khách hàng. Trường nhạy cảm có giá trị là object hoặc mảng thì che nguyên khối.
  - Số tài khoản (`account`, `accountNo`, `accountNumber`, các tên custody và tiểu khoản) giữ 3 ký tự cuối (`***789`); giá trị từ 3 ký tự trở xuống che hoàn toàn.
  - `Bearer <token>`, giá trị dạng JWT, và user info/query/fragment của URL nằm trong văn bản. Tối đa 3 lớp escape (`\uXXXX`, `\"`, `%XX`) được giải mã để quét lần hai.
  - Body của request và response xác thực (đường dẫn dưới `/api/v3/auth/`, gồm cả làm mới token) hiện `[redacted: auth body]`.
  - Khóa `code` chỉ bị che ở body request của lệnh gọi dưới `/api/v3/trading/` (mã FCO).
  - Dữ liệu nghiệp vụ (mã chứng khoán, giá, khối lượng, mã lệnh, số dư) KHÔNG che.
- **Fail closed:** khi việc che lỗi hoặc quá ngân sách 250 ms thì trường đó hiện `[redacted: unable to log body]` (hoặc `[redacted: unable to log headers]`, `[redacted: unable to log query]`; đường dẫn hiện `[redacted]`). Tương tự với JSON lồng quá 64 tầng, body tự nhận là JSON nhưng không phân tích được và có nhắc từ khóa nhạy cảm, và request dưới `/api/v3/trading/` có JSON không phân tích được. Dòng không dựng được thì không in.
- **Giới hạn kích thước:** đường dẫn, query, header và body mỗi phần bị cắt còn 4096 byte sau khi che, kèm ` [truncated N bytes]`. Body lớn hơn 4 MiB không được xem xét (`[body skipped: N bytes]`); body có `Content-Type` không phải JSON, text, XML hay form hiện `[binary N bytes]`.
- **Giới hạn đã biết của việc che:**
  - JSON lồng 6 tầng JSON trở lên (một chuỗi JSON nằm trong chuỗi của một JSON khác; văn bản gốc tính là tầng 1) có thể để lọt bí mật ở query, đường dẫn hoặc header (ở body: từ 7 tầng).
  - Bí mật có chứa `&` đã encode ở query bị cắt: `token=A%26B` hiện `token=[redacted]&B`.
  - Cú pháp JSON hỏng ở query, đường dẫn hoặc header (ví dụ `{"token";"V"}`) có thể không được che.
  - `Basic <credential>` nằm ngoài header `Authorization` không được che.
  - Văn xuôi có chứa từ nhạy cảm có thể bị che dư (`Bearer bonds`, `key: lime pie`).
  - Body tự nhận là JSON, không phân tích được và có từ phổ biến như `key`, `pin`, `session` thì không được hiện.
  - `msg` của server và `ResponseBody` của lỗi chưa được tính năng này che: nội dung do server gửi có thể vào `Error()` và các dòng log ERROR. Đừng log `ResponseBody`.

### Lệnh theo lô (batch)

```go
res, err := trading.Trading.PlaceBatchOrders([]tr.BatchPlaceOrderItem{
    {AccountNo: "1234561", Symbol: "VNM", Side: tr.OrderSideBuy, Quantity: 100, Price: 25.5, OrderType: tr.OrderTypeLO},
})
res, err = trading.Trading.CancelBatchOrders([]tr.BatchCancelOrderItem{{AccountNo: "1234561", ClientRequestID: "abc"}})
```

Tối đa `MaxBatchOrders` lệnh; chỉ cần một lệnh sai là cả lô bị từ chối tại SDK; cả body được ký một lần. Giới hạn: `MaxBatchOrders` mặc định của SDK là **20**; code server (`MaxBatchOrderCount`) mặc định 50; giá trị production chưa xác nhận. Việc đổi mặc định thuộc người có thẩm quyền về hạn mức lệnh: SDK chưa đổi. Nếu server cho phép lô lớn hơn, tăng `config.MaxBatchOrders` một cách có chủ ý.

### Trading WebSocket

Gói `tradingws` gửi lệnh đã ký qua WebSocket (`Config.TradingWSURL()`). Đây là tính năng opt-in: `Trading`/`Stream` không tự kết nối tới nó.

```go
import "github.com/SSI-Securities-Inc/ssi-sdk-go/v3/tradingws"

ws, err := tradingws.NewClient(config.TradingWSURL(),
    func() (string, error) { return auth.AccessToken(), nil }, config.PrivateKey)
if err != nil { log.Fatal(err) }
defer ws.Close()

svc := tradingws.NewService(ws, config)
ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
defer cancel()
if err := ws.Connect(ctx); err != nil { log.Fatal(err) }

resp, err := svc.PlaceOrder(ctx, "1234561", "VNM", tr.OrderSideBuy, 100, 25.5, tr.OrderTypeLO, "")
```

- Lệnh làm thay đổi trạng thái cần `PrivateKey`; thiếu key thì lỗi ngay (không gửi).
- Chữ ký: `WithSignatureEncoding` (`auto` mặc định: ký dạng **hex**, như REST; `base64`; `hex`). Server từ chối chữ ký (401006/401008/401013) thì trả `*fc.TradingWSError` ngay với mã của server; SDK **không** gửi lại lệnh (ở mọi chế độ), vì gửi lại có thể làm trùng lệnh. Key đăng ký cho chữ ký base64 thì đặt `WithSignatureEncoding(tradingws.EncodingBase64)`.
- Lệnh bị timeout **không** được gửi lại. Frame từ chối `{"code","msg"}` sau khi upgrade làm `Connect` lỗi. Khi `remaining == 0` SDK chờ `resetMs` (tối đa 2 giây).
- Chỉ chấp nhận `wss://`. Token không bao giờ xuất hiện trong thông báo lỗi.
- Sự kiện (order/portfolio): `svc.SubscribeOrderEvents("1234561")`, nhận qua `ws.SetOnEvent(...)`.
- `serverProcessingTime` (`Response.ServerProcessingTime`, `*float64`, mili-giây) và `receivedTime` chỉ có ở frame trả lời trực tiếp một lệnh, không có ở push, ack subscribe hay frame từ chối. Frame broadcast `{channel, topic, data}` đến qua `SetOnEvent`; `tradingws.TradingEventFromFrame(frame)` lấy kind (order/portfolio/unknown), `Data` giữ nguyên như đã decode; `String()` chỉ in kind vì topic có số tài khoản.
- `SetOnClose` / `LastCloseInfo` trên `tradingws.Client` và `tradingws.Service`: xem [mục 6.1](#61-thiết-lập-callback). Trading WebSocket không tự kết nối lại và server không resume: tạo lại kết nối rồi subscribe lại.

**Lệnh theo lô có kiểu (WebSocket):**

```go
res, err := svc.PlaceBatchOrders(ctx, []tr.BatchPlaceOrderItem{
    {AccountNo: "1234561", Symbol: "VNM", Side: tr.OrderSideBuy, Quantity: 100, Price: 25.5, OrderType: tr.OrderTypeLO},
})
res, err = svc.CancelBatchOrders(ctx, []tr.BatchCancelOrderItem{{AccountNo: "1234561", ClientRequestID: "abc"}})
```

Trả `*trading.BatchOrderResponse` (`BatchRequestID`, `Results[]`; mục huỷ có thêm `ClientCancelID`, `OrderID`). `BatchNewOrders` / `BatchCancelOrders` vẫn trả `*Response` thô. Trên đường WebSocket này `Results[i].Success` chỉ `true` khi JSON là boolean `true` (chuỗi `"true"`, `1`, `null`, object hay thiếu khoá đều là `false`); `result` bất thường cho `Results` rỗng và không báo lỗi. `Success = true` chỉ nghĩa server đã nhận lệnh đó; trạng thái cuối của từng lệnh đến qua sự kiện `order.<account>`. Lệnh bị từ chối (ví dụ 503) trả lỗi sau đúng một frame, không retry. Đường REST giữ cách đọc `Success` linh hoạt như cũ.

**Subscribe có chờ ack:**

```go
ack, err := svc.SubscribeOrderEventsWithAck(ctx, "1234561", tradingws.WithAckTimeoutMs(5000))
if err != nil { /* *fc.TradingWSError (server từ chối), *fc.WebSocketError (timeout/đóng), hoặc ctx.Err() */ }
if ack.Partial { /* xem ack.Rejected, ví dụ [{Denied (account) 1}] */ }
if ack.Unparsed { /* một phần text ack không nhận ra: kiểm tra lại trạng thái subscribe bằng cách khác */ }
```

`SubscribeWithAck(ctx, channel, topics, opts...)` của `tradingws.Client`, `SubscribeOrderEventsWithAck` và `SubscribePortfolioEventsWithAck` của `tradingws.Service` chờ ack và trả `*SubscribeAckResult{Method, Channel, Status, Message, Subscribed, Rejected, Partial, Unparsed}`. `Status` chỉ là `"ok"` hoặc `"error"`: ack `error` hoặc status lạ trả `*fc.TradingWSError` với `ErrorCode` `SUBSCRIBE_ERROR`; không có ack trong `WithAckTimeoutMs` (mặc định = timeout request) hoặc đóng kết nối khi đang chờ trả `*fc.WebSocketError`. `Subscribed` và `RejectedCategory.Count` là số; `tradingws.AckCountUnknown` (`-1`) nghĩa là không đọc được. `Message` do SDK dựng từ phần nhận ra được (server ghi tên topic = số tài khoản vào text ack nên SDK không chuyển text đó cho bạn); hãy dùng `Subscribed`/`Rejected`/`Partial`. Ack từ chối một phần vẫn có `Status` `"ok"`; danh mục: `Invalid`, `Denied (scope)`, `Denied (account)`, `Rejected (subscription limit reached)`. Tên topic không bao giờ nằm trong kết quả, lỗi hay log. Các lần gọi chạy lần lượt trên một client; `Subscribe*` cũ không đổi, không chờ và không nằm trong hàng đợi (đừng chạy song song trên cùng channel). `RejectionError` / `Client.Rejection()` vẫn giữ text nguyên văn của server. **Giới hạn:** ack không có `id` nên khớp theo method + channel; nếu một lần hết thời gian, ack đến muộn có thể bị lần subscribe kế cùng channel nhận nhầm: sau timeout hãy chờ và kiểm tra lại trước khi subscribe lại. Kết quả dựa vào text ack của server nên có thể đổi theo phiên bản server.

**`QueryOrderBook` bắt buộc `FromDate` và `ToDate`:**

```go
resp, err := svc.QueryOrderBook(ctx, tradingws.OrderBookQuery{
    AccountNo: "1234561", FromDate: "2026/12/01", ToDate: "2026/12/05",
})
```

`AccountNo`, `FromDate`, `ToDate` (`YYYY/MM/DD`, `FromDate <= ToDate`) là bắt buộc; thiếu, rỗng hay chỉ khoảng trắng trả `*fc.ValidationError` ngay (không gửi frame) thay vì nhận 400004 từ server. `Symbol`, `OrderStatus`, `PageIndex`, `PageSize` là tuỳ chọn.

Thời gian chờ khi server báo `remaining == 0`: `resetMs` do server gửi được kẹp trong 0..1 giờ trước khi chuyển đổi (trước đây giá trị quá lớn tràn thành thời gian chờ âm và client không bị chặn), rồi vẫn bị kẹp bởi `WithMaxRateLimitWaitMs` (mặc định 2 giây).

---

## API Reference

### Enums

Tất cả enum của Go SDK được chia theo package tương ứng:

#### `trading.OrderSide`
Package: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading`

| Giá trị | Value | Mô tả |
|---------|-------|-------|
| `OrderSideBuy` | `"B"` | Mua |
| `OrderSideSell` | `"S"` | Bán |

#### `trading.OrderType`
Package: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading`

| Giá trị | Value | Mô tả |
|---------|-------|-------|
| `OrderTypeLO` | `"LO"` | Lệnh giới hạn (Limit Order) |
| `OrderTypeMTL` | `"MTL"` | Market To Limit |
| `OrderTypeMP` | `"MP"` | Market Price |
| `OrderTypeATO` | `"ATO"` | At The Open |
| `OrderTypeATC` | `"ATC"` | At The Close |
| `OrderTypeMOK` | `"MOK"` | Match Or Kill |
| `OrderTypeMAK` | `"MAK"` | Match And Kill |
| `OrderTypePLO` | `"PLO"` | Post Lunch Order |

#### `trading.OrderStatus`
Package: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/trading`

| Giá trị | Value | Mô tả |
|---------|-------|-------|
| `OrderStatusPending` | `"PD"` | Đang chờ |
| `OrderStatusPendingApproval` | `"WA"` | Chờ duyệt |
| `OrderStatusReady` | `"RS"` | Sẵn sàng |
| `OrderStatusSent` | `"SD"` | Đã gửi |
| `OrderStatusQueued` | `"QU"` | Đã xếp hàng |
| `OrderStatusFilled` | `"FF"` | Khớp toàn bộ |
| `OrderStatusPartialFilled` | `"PF"` | Khớp một phần |
| `OrderStatusPartialCancelled` | `"FFPC"` | Khớp một phần + huỷ phần còn lại |
| `OrderStatusPendingModify` | `"WM"` | Chờ sửa |
| `OrderStatusPendingCancel` | `"WC"` | Chờ huỷ |
| `OrderStatusCancelled` | `"CL"` | Đã huỷ |
| `OrderStatusRejected` | `"RJ"` | Bị từ chối |
| `OrderStatusExpired` | `"EX"` | Hết hạn |
| `OrderStatusPreSession` | `"IAV"` | Phiên trước |

#### `market.Board`
Package: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market`

| Sàn | Value | Mô tả |
|-----|-------|-------|
| `BoardHOSE` | `"HOSE"` | Sàn HOSE |
| `BoardHNX` | `"HNX"` | Sàn HNX |
| `BoardUPCOM` | `"UPCOM"` | Sàn UPCOM |

#### `account.AccountType`
Package: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/account`

| Giá trị | Value | Mô tả |
|---------|-------|-------|
| `AccountTypeEquity` | `"Cash"` | Tài khoản cơ sở |
| `AccountTypeEquityMargin` | `"Margin"` | Tài khoản ký quỹ |
| `AccountTypeDerivative` | `"Derivative"` | Tài khoản phái sinh |

#### `market.Timeframe`
Package: `github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market`

| Giá trị | Value | Mô tả |
|---------|-------|-------|
| `TimeframeMinute1` | `"1m"` | 1 phút |
| `TimeframeMinute3` | `"3m"` | 3 phút |
| `TimeframeMinute5` | `"5m"` | 5 phút |
| `TimeframeMinute15` | `"15m"` | 15 phút |
| `TimeframeHour1` | `"1h"` | 1 giờ |
| `TimeframeDay1` | `"1d"` | 1 ngày |
| `TimeframeWeek1` | `"1w"` | 1 tuần *(chưa được API v3 hỗ trợ)* |
| `TimeframeMonth1` | `"1M"` | 1 tháng *(chưa được API v3 hỗ trợ)* |

---

### Models

#### Authentication

**`auth.Token`** — Kết quả xác thực

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccessToken` | `string` | Token truy cập |
| `TokenType` | `string` | Loại token (mặc định `"Bearer"`) |
| `ExpiresAt` | `int64` | Thời điểm hết hạn (timestamp) |
| `RefreshToken` | `string` | Token làm mới |
| `RefreshTokenExpiresAt` | `int64` | Thời điểm refresh token hết hạn |

#### Account

**`account.Account`** — Thông tin tài khoản

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `AccountType` | `AccountType` | Loại tài khoản |

#### Market Data

**`market.OHLCData`** — Dữ liệu nến OHLC

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Symbol` | `string` | Mã chứng khoán |
| `TradingDate` | `string` | Ngày giao dịch |
| `OpenPrice` | `float64` | Giá mở cửa |
| `HighPrice` | `float64` | Giá cao nhất |
| `LowPrice` | `float64` | Giá thấp nhất |
| `ClosePrice` | `float64` | Giá đóng cửa |
| `Volume` | `int` | Khối lượng (cắt phần lẻ về 0) |
| `Value` | `float64` | Giá trị giao dịch |
| `OpenPriceRaw` / `HighPriceRaw` / `LowPriceRaw` / `ClosePriceRaw` / `ValueRaw` / `VolumeRaw` | `string` | Chuỗi đúng như server gửi (`""` khi thiếu/null); không nằm trong `json.Marshal` |

`MarketIndexSummary`, `SecuritiesSummary` và `SecuritiesInfo` cũng có các trường `...Raw` (xem [CHANGELOG.md](CHANGELOG.md)). `SecuritiesInfo.Index` và `SecuritiesSummary.Ceiling`/`Floor`/`RefPrice` được đánh dấu `Deprecated`: server không gửi các trường này.

**`market.MarketIndexes`** — Thông tin chỉ số

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Index` | `string` | Mã chỉ số |
| `IndexName` | `string` | Tên chỉ số |
| `Board` | `*Board` | Sàn giao dịch |

**`market.MarketIndexSummary`** — Tổng hợp chỉ số

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `TradingDate` | `string` | Ngày giao dịch |
| `IndexValue` | `float64` | Giá trị chỉ số |
| `IndexChange` | `float64` | Thay đổi |
| `IndexChangePercent` | `float64` | Thay đổi (%) |
| `TotalTrade` | `int` | Tổng KL giao dịch |
| `TotalTradeValue` | `float64` | Tổng giá trị giao dịch |
| `TotalMatch` | `int` | Tổng KL khớp lệnh |
| `TotalMatchValue` | `float64` | Tổng giá trị khớp lệnh |
| `TotalDeal` | `int` | Tổng KL thoả thuận |
| `TotalDealValue` | `float64` | Tổng giá trị thoả thuận |
| `TotalAdvanceStock` | `int` | Số mã tăng |
| `TotalDeclineStock` | `int` | Số mã giảm |
| `TotalSteadyStock` | `int` | Số mã đứng giá |
| `TotalCeilingStock` | `int` | Số mã trần |
| `TotalFloorStock` | `int` | Số mã sàn |
| `TotalPropBuy` | `int` | KL mua tự doanh |
| `TotalPropBuyValue` | `float64` | Giá trị mua tự doanh |
| `TotalPropSell` | `int` | KL bán tự doanh |
| `TotalPropSellValue` | `float64` | Giá trị bán tự doanh |

**`market.SecuritiesInfo`** — Thông tin chứng khoán

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Symbol` | `string` | Mã chứng khoán |
| `Board` | `*Board` | Sàn giao dịch |
| `Index` | `string` | Chỉ số |
| `SymbolNameVi` | `string` | Tên tiếng Việt |
| `SymbolNameEn` | `string` | Tên tiếng Anh |
| `LotSize` | `int` | Lô giao dịch |
| `MaturityDate` | `string` | Ngày đáo hạn |
| `FirstTradingDate` | `string` | Ngày giao dịch đầu tiên |
| `LastTradingDate` | `string` | Ngày giao dịch cuối cùng |
| `CWUnderlyingSymbol` | `string` | Mã CK cơ sở (CW) |
| `CWExercisePrice` | `float64` | Giá thực hiện (CW) |
| `CWExecutionRatio` | `float64` | Tỷ lệ chuyển đổi (CW) |
| `ListedShares` | `int` | Số CP niêm yết |
| `ICBCode` | `string` | Mã ngành ICB |
| `ICBName` | `string` | Tên ngành ICB |
| `IIndex` | `float64` | Chỉ số I |
| `INAV` | `float64` | NAV (ETF) |
| `OpenInterest` | `float64` | Khối lượng mở (phái sinh) |
| `SettlementPrice` | `float64` | Giá thanh toán (phái sinh) |

**`market.SecuritiesSummary`** — Tổng hợp chứng khoán

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Symbol` | `string` | Mã chứng khoán |
| `TradingDate` | `string` | Ngày giao dịch |
| `PriceChange` | `float64` | Thay đổi giá |
| `PriceChangePercent` | `float64` | Thay đổi giá (%) |
| `OpenPrice` | `float64` | Giá mở cửa |
| `HighPrice` | `float64` | Giá cao nhất |
| `LowPrice` | `float64` | Giá thấp nhất |
| `ClosePrice` | `float64` | Giá đóng cửa |
| `AveragePrice` | `float64` | Giá trung bình |
| `TotalMatch` | `int` | Tổng KL khớp |
| `TotalMatchValue` | `float64` | Tổng giá trị khớp |
| `TotalBuy` | `int` | Tổng KL mua |
| `TotalTradeBuy` | `float64` | Giá trị mua |
| `TotalSell` | `int` | Tổng KL bán |
| `TotalTradeSell` | `float64` | Giá trị bán |
| `TotalForeignBuy` | `int` | KL mua khối ngoại |
| `TotalForeignBuyValue` | `float64` | GT mua khối ngoại |
| `TotalForeignSell` | `int` | KL bán khối ngoại |
| `TotalForeignSellValue` | `float64` | GT bán khối ngoại |
| `RemainForeignRoom` | `int` | Room ngoại còn lại |
| `TotalForeignRoom` | `int` | Tổng room ngoại |
| `TotalDeal` | `int` | KL giao dịch thỏa thuận |
| `TotalDealValue` | `float64` | GT giao dịch thỏa thuận |
| `OpenInterest` | `float64` | Khối lượng mở (phái sinh) |
| `SettlementPrice` | `float64` | Giá thanh toán (phái sinh) |

#### Portfolio

**`portfolio.EquityAccountBalance`** — Số dư tài khoản cơ sở

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `AccountBalance` | `float64` | Số dư tài khoản |
| `TotalDebt` | `float64` | Tổng nợ |
| `InterestLoan` | `float64` | Lãi vay |
| `OverdueFeeLoan` | `float64` | Phí vay quá hạn |
| `Withdrawable` | `float64` | Tiền rút được |
| `OnHoldCash` | `float64` | Tiền tạm giữ |
| `SellUnmatched` | `float64` | Bán chưa khớp |
| `SellT0` / `SellT1` / `SellT2` | `float64` | Bán T+0/1/2 |
| `BuyUnmatched` | `float64` | Mua chưa khớp |
| `BuyT0` / `BuyT1` / `BuyT2` | `float64` | Mua T+0/1/2 |
| `AdvanceCashT0` / `AdvanceCashT1` | `float64` | Ứng trước T+0/1 |
| `HoldSubscription` | `float64` | Giữ đăng ký |
| `Dividend` | `float64` | Cổ tức chờ về/đã ghi nhận |
| `HasInterestLoan` / `HasOverdueFeeLoan` / `HasAdvanceCashT0` / `HasAdvanceCashT1` / `HasDividend` | `bool` | `true` khi response có số cho trường tương ứng (phân biệt `0` với "server không gửi") |

**`portfolio.DerivativeAccountBalance`** — Số dư tài khoản phái sinh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `AccountBalance` | `float64` | Số dư tài khoản |
| `Fee` / `Commission` / `Interest` | `float64` | Phí / Hoa hồng / Lãi |
| `ExtInterest` | `float64` | Lãi ngoài |
| `Loan` | `float64` | Khoản vay |
| `DeliveryAmount` | `float64` | Giá trị chuyển giao |
| `FloatingPL` / `TradingPL` / `TotalPL` | `float64` | Lãi/lỗ |
| `Withdrawable` | `float64` | Rút được |
| `CashSSI` / `CashVSDC` | `float64` | Tiền tại SSI / VSDC |
| `ValidNonCashSSI` / `ValidNonCashVSDC` | `float64` | Tài sản phi tiền mặt |
| `WithdrawableSSI` / `WithdrawableVSDC` | `float64` | Tiền rút được tại SSI / VSDC (hàm `CashWithdrawableSSI()`/`CashWithdrawableVSDC()` cũ vẫn còn, deprecated) |

**`portfolio.EquityPosition`** — Vị thế cơ sở

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `Symbol` | `string` | Mã chứng khoán |
| `Quantity` | `int` | Tổng số lượng |
| `BlockQuantity` | `int` | SL phong toả |
| `DividendQuantity` | `int` | SL cổ tức |
| `BuyingQuantity` / `BoughtQuantity` | `int` | SL đang mua / đã mua |
| `SellingQuantity` / `SoldQuantity` | `int` | SL đang bán / đã bán |
| `T1SellQuantity` / `T2SellQuantity` | `int` | SL bán T+1/2 |
| `T1BuyQuantity` / `T2BuyQuantity` | `int` | SL mua T+1/2 |
| `CostPrice` | `float64` | Giá vốn |
| `MortgageQuantity` | `int` | SL cầm cố |
| `SellableQuantity` | `int` | Số lượng bán được |
| `RestrictedQuantity` | `int` | SL hạn chế |

**`portfolio.DerivativePosition`** — Vị thế phái sinh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `Symbol` | `string` | Mã hợp đồng |
| `Long` / `Short` / `Net` | `int` | Vị thế mua / bán / ròng |
| `BidAvgPrice` / `AskAvgPrice` | `float64` | Giá TB mua / bán |
| `TradePrice` | `float64` | Giá giao dịch |
| `FloatingPL` / `TradingPL` | `float64` | Lãi/lỗ |

**`portfolio.Order`** — Thông tin lệnh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `ClientRequestID` | `string` | ID yêu cầu client |
| `OrderID` | `string` | ID lệnh |
| `Symbol` | `string` | Mã chứng khoán |
| `Side` | `OrderSide` | Mua/Bán |
| `OrderType` | `OrderType` | Loại lệnh |
| `Price` / `AvgPrice` | `float64` | Giá đặt / Giá TB khớp |
| `PriceText` | `string` | Giá dạng chữ (ATO/ATC/MP...) khi lệnh không có giá số; lúc đó `Price` = 0 |
| `Quantity` | `int` | SL đặt |
| `OSQuantity` | `*int` | SL chờ khớp (`nil`: server không gửi) |
| `FilledQuantity` | `int` | SL đã khớp |
| `CancelQuantity` | `int` | SL đã huỷ |
| `Status` | `OrderStatus` | Trạng thái lệnh |
| `InputTime` / `ModifyTime` | `string` | Thời gian đặt / sửa |
| `Message` | `string` | Thông báo |

#### Trading

**`trading.PlaceOrderResponse`** — Kết quả đặt lệnh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `OrderID` | `string` | ID lệnh |
| `ClientRequestID` | `string` | ID yêu cầu client |
| `Status` | `OrderStatus` | Trạng thái |

**`trading.ModifyOrderResponse`** — Kết quả sửa lệnh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `ClientModifyID` | `string` | ID yêu cầu sửa |
| `OrderID` | `string` | ID lệnh |
| `ClientRequestID` | `string` | ID yêu cầu gốc |
| `Status` | `OrderStatus` | Trạng thái |

**`trading.CancelOrderResponse`** — Kết quả huỷ lệnh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `ClientCancelID` | `string` | ID yêu cầu huỷ |
| `OrderID` | `string` | ID lệnh |
| `ClientRequestID` | `string` | ID yêu cầu gốc |
| `Status` | `OrderStatus` | Trạng thái |

**`trading.MaxBuySellResponse`** — Sức mua/bán tối đa

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` | `string` | Số tài khoản |
| `Symbol` | `string` | Mã chứng khoán |
| `MaxBuyQuantity` | `int` | SL mua tối đa |
| `MaxSellQuantity` | `int` | SL bán tối đa |
| `MarginRatio` | `*string` | Tỷ lệ ký quỹ (`nil` với tài khoản phái sinh) |
| `PurchasingPower` | `*int` | Sức mua (`nil` với tài khoản phái sinh). `PurchasePower()` cũ còn lại, deprecated |

#### Streaming Messages

**`stream.TradeMessage`** — Dữ liệu khớp lệnh

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `DataType` | `DataTypeTrade` |
| `TradingTime` | `string` | Thời gian |
| `Symbol` | `string` | Mã CK |
| `Price` | `float64` | Giá khớp |
| `Quantity` | `int` | KL khớp |
| `Side` | `string` | Bên mua/bán (`"B"`, `"S"`, `"U"`) |
| `TotalVolume` | `int` | Tổng KL |
| `Open` / `High` / `Low` / `Avg` | `*float64` | Giá mở/cao/thấp/TB (`nil` khi server không gửi) |

**`stream.OrderStatusMessage`** — Trạng thái lệnh (`order.<account>`)

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `AccountNo` / `ClientRequestID` / `OrderID` / `Symbol` | `string` | Định danh lệnh |
| `Side` / `OrderType` / `Status` | enum | Giá trị lạ từ server được giữ nguyên dạng chuỗi |
| `Price` / `PriceText` | `float64` / `string` | Giá số / giá chữ (ATO, ATC, MP) |
| `AvgPrice` / `AvgPriceText` | `float64` / `string` | Giá TB khớp số / chữ |
| `Quantity` / `OSQuantity` / `FilledQuantity` / `CancelQuantity` | `int` | Số lượng |
| `InputTime` / `ModifiedTime` | `string` | Thời gian đặt / sửa |
| `RejectReason` / `ErrorCode` / `ErrorMessage` / `Message` | `string` | Thông tin từ chối/lỗi |

**`stream.OrderMatchMessage`** — Lệnh khớp (`orderMatchEvent`): `MatchPrice`, `MatchQty` và định danh lệnh.

**`stream.PortfolioMessage`** — Vị thế phái sinh (`portfolio.<account>`): `Symbol`, `LongQty`, `ShortQty`, `Net`, `PositionType`; `BidAvgPrice`, `AskAvgPrice`, `TradePrice`, `MarketPrice`, `FloatingPL`, `TradingPL` là `*float64`. `TotalAsset`/`CashBalance`/`StockValue` (con trỏ) server không gửi — deprecated.

**`stream.IntervalMessage`** — Dữ liệu OHLCV theo interval

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `DataType` | `DataTypeTrade` |
| `IntervalTime` | `string` | Thời gian interval |
| `TradingTime` | `string` | Thời gian giao dịch |
| `Symbol` | `string` | Mã CK |
| `Open` / `High` / `Low` / `Close` | `float64` | Giá OHLC |
| `Volume` | `int` | Khối lượng |

**`stream.QuoteMessage`** — Dữ liệu giá bid/ask

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `DataType` | `DataTypeQuote` |
| `TradingTime` | `string` | Thời gian |
| `Symbol` | `string` | Mã CK |
| `BidPrices` / `BidVolumes` | `[]float64` / `[]int` | Giá/KL bid |
| `AskPrices` / `AskVolumes` | `[]float64` / `[]int` | Giá/KL ask |

**`stream.ForeignRoomMessage`** — Room nước ngoài

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `DataType` | `DataTypeRoom` |
| `TradingTime` | `string` | Thời gian |
| `Symbol` | `string` | Mã CK |
| `TotalRoom` / `CurrentRoom` | `int` | Tổng room / Room còn lại |
| `BuyQuantity` / `BuyValue` | `int` | KL/Giá trị mua NN |
| `SellQuantity` / `SellValue` | `int` | KL/Giá trị bán NN |

**`stream.PutMessage`** — Thoả thuận

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `DataType` | `DataTypePut` |
| `TradingTime` | `string` | Thời gian |
| `Symbol` | `string` | Mã CK |
| `Price` | `float64` | Giá |
| `Quantity` | `int` | Khối lượng |
| `TotalQuantity` / `TotalValue` | `int` | Tổng KL / Tổng giá trị |

**`stream.OddLotMessage`** — Lô lẻ

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `DataType` | `DataTypeOddLot` |
| `TradingTime` | `string` | Thời gian |
| `Symbol` | `string` | Mã CK |
| `Price` | `float64` | Giá |
| `Quantity` | `int` | Khối lượng |
| `BidPrices` / `BidVolumes` | `[]float64` / `[]int` | Giá/KL bid |
| `AskPrices` / `AskVolumes` | `[]float64` / `[]int` | Giá/KL ask |

**`stream.MarketStatusMessage`** — Trạng thái thị trường

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Market` | `string` | Thị trường |
| `Status` | `string` | Trạng thái |
| `TradingDate` | `string` | Ngày giao dịch |

**`stream.OrderStatusMessage`** — Trạng thái lệnh (streaming)

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `StreamingType` | `StreamingTypeOrder` |
| `AccountNo` | `string` | Số tài khoản |
| `ClientRequestID` / `OrderID` | `string` | ID yêu cầu / ID lệnh |
| `Symbol` | `string` | Mã CK |
| `Side` | `OrderSide` | Mua/Bán |
| `OrderType` | `OrderType` | Loại lệnh |
| `Price` | `float64` | Giá |
| `Quantity` / `OSQuantity` / `FilledQuantity` / `CancelQuantity` | `int` | SL đặt / chờ / khớp / huỷ |
| `Status` | `OrderStatus` | Trạng thái |
| `InputTime` / `ModifyTime` | `string` | Thời gian đặt / sửa |
| `Message` | `string` | Thông báo (Lý do từ chối) |

**`stream.PortfolioMessage`** — Thay đổi danh mục (streaming)

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Type` | `StreamingType` | `StreamingTypePortfolio` |
| `AccountNo` | `string` | Số tài khoản |
| `TotalAsset` | `float64` | Tổng tài sản |
| `CashBalance` | `float64` | Số dư tiền |
| `StockValue` | `float64` | Giá trị chứng khoán |
| `NotifyID` / `ConnectionID` | `string` | ID thông báo / ID kết nối (rỗng khi thiếu hoặc null). `notifyId` lớn hơn 2^53 bị decoder `float64` đọc sai |

Lưu ý: `StreamingTypeFCOOrder` (`"fcoEvent"`) là `eventType` của cập nhật FCO; `ParseTradingMessage` vẫn đưa frame đó về `*stream.FCOOrderUpdateMessage`. Với `stream.OrderStatusMessage`, `Message` luôn là lý do từ chối (`rejectReason`); `ErrorCode` được đọc từ `errorCode` nhưng server hiện để trống.

**`stream.HeartbeatMessage`** — Heartbeat

| Trường | Kiểu | Mô tả |
|--------|------|-------|
| `Method` | `StreamingMethod` | Method |
| `Channel` | `StreamingChannel` | Channel |
| `Status` | `string` | Trạng thái |
| `Message` | `string` | Thông báo |

---

### Clients & Services

| Client | Service / Field | Truy cập | Mô tả |
|--------|---------|---------|-------|
| `Auth` | `TokenManager` | `auth.TokenManager` | Xác thực, OTP, refresh token |
| `Data` | `MarketData` | `data.MarketData` | OHLC, chỉ số, chứng khoán, securities summary |
| `Trading` | `Trading` | `trading.Trading` | Đặt/sửa/huỷ lệnh, sức mua/bán |
| `Trading` | `Account` | `trading.Account` | Thông tin tài khoản |
| `Trading` | `Portfolio` | `trading.Portfolio` | Số dư, vị thế, sổ lệnh, PPMMR |
| `Stream` | `Streaming` | `stream.Streaming` | Streaming realtime qua WebSocket |
X

Xem thêm: [CHANGELOG.md](CHANGELOG.md) (thay đổi và breaking changes của 3.4.2), [API_METHODS.md](API_METHODS.md) (danh sách method), [AGENT.md](AGENT.md) (hướng dẫn cho AI agent).
