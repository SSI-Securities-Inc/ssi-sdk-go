package market

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/httplog"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/transport"
)

// Bulk OHLC file download: GET data/file lists one-time download links, GET data/download sends
// the Parquet file. The SDK saves each file exactly as the server sends it and does not read it.
//
// Behaviour in short (see the DownloadOHLC* methods for the details):
//   - 1m files are one per Monday-Sunday week, 15m files one per month, 1d is one file for the
//     symbol. A file covers more than the range asked for; filter the rows yourself.
//   - A 1m range longer than two months is split into several requests; a week that sits on a
//     seam is downloaded once.
//   - Files are saved under names the SDK builds itself, in a temporary file first and then renamed,
//     so a failed download never leaves a half file under the final name.
//   - The download link and its token are never logged, returned or put in an error.

const (
	downloadMaxSymbolLen = 12
	// chunkMonths is the longest 1m range one data/file request may cover (two calendar months).
	chunkMonths = 2

	defaultMaxFileBytes int64 = 2 << 30
	defaultMaxRequests        = 60
	defaultFileDeadline       = 30 * time.Minute

	// maxFileAttempts is the number of tries per file, every kind of retry counted together.
	maxFileAttempts = 3
	// maxFilesPerResponse bounds the list one data/file answer may carry.
	maxFilesPerResponse = 1000

	noDataMsg            = "No data in requested range"
	codeTokenDenied      = "403214"
	codeTokenUnavailable = "503207"
	// codeDownloadBusy is the 429 answer "too many parallel downloads"; any other 429 is final.
	codeDownloadBusy = "429212"

	requestDayLayout  = "2006/01/02"
	responseDayLayout = "2006-01-02"

	// vietnamOffset is UTC+7. "Today" is the date in Vietnam (the server's rule), never the
	// machine's time zone.
	vietnamOffset = 7 * time.Hour

	retryBackoffBase = 500 * time.Millisecond
)

// DownloadOption tunes one DownloadOHLC* call.
type DownloadOption func(*downloadOptions)

type downloadOptions struct {
	overwrite    bool
	maxFileBytes int64
	maxRequests  int
	fileDeadline time.Duration
}

// WithOverwrite sets whether an existing file is replaced. The default is false: a file that is
// already there is kept, not downloaded again, and reported with AlreadyExisted = true. The file
// of the current period (this week for 1m, this month for 15m, and the 1d file) grows over time,
// so a kept copy can lack the newest data; pass WithOverwrite(true) to refresh it.
func WithOverwrite(overwrite bool) DownloadOption {
	return func(o *downloadOptions) { o.overwrite = overwrite }
}

// WithMaxFileBytes sets the largest single file accepted (default 2 GiB). A bigger one is
// cancelled and removed.
func WithMaxFileBytes(n int64) DownloadOption {
	return func(o *downloadOptions) { o.maxFileBytes = n }
}

// WithMaxRequests sets the most data/file requests one call may make (default 60, about ten years
// of 1m data). A call that needs more is refused before anything is sent.
func WithMaxRequests(n int) DownloadOption {
	return func(o *downloadOptions) { o.maxRequests = n }
}

// WithFileDeadline sets the most time one file may take in total (default 30 minutes), every
// attempt, wait and new link of that file counted together. When it runs out the file fails with
// an *ssi.APIError at once: no further attempt and no new link.
func WithFileDeadline(d time.Duration) DownloadOption {
	return func(o *downloadOptions) { o.fileDeadline = d }
}

func newDownloadOptions(opts []DownloadOption) (downloadOptions, error) {
	o := downloadOptions{
		maxFileBytes: defaultMaxFileBytes,
		maxRequests:  defaultMaxRequests,
		fileDeadline: defaultFileDeadline,
	}
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	if o.maxFileBytes <= 0 {
		return o, ssi.NewValidationError("WithMaxFileBytes must be positive")
	}
	if o.maxRequests <= 0 {
		return o, ssi.NewValidationError("WithMaxRequests must be positive")
	}
	if o.fileDeadline <= 0 {
		return o, ssi.NewValidationError("WithFileDeadline must be positive")
	}
	return o, nil
}

// downloadSpec is a validated request: what to list and in which date chunks.
type downloadSpec struct {
	symbol string
	tf     Timeframe
	daily  bool
	chunks []dateChunk
}

// dateChunk is one inclusive date range (UTC midnights) of one data/file request.
type dateChunk struct {
	from, to time.Time
}

// fileEntry is one file the server listed. link is a one-time secret: it is used for the download
// and nowhere else.
type fileEntry struct {
	date       string
	link       string
	start, end time.Time
}

// DownloadOHLCByDate downloads the file(s) that cover one day: DownloadOHLCByRange(date, date).
func (s *Service) DownloadOHLCByDate(ctx context.Context, symbol string, tf Timeframe, date, destDir string, opts ...DownloadOption) ([]OHLCFile, error) {
	return s.DownloadOHLCByRange(ctx, symbol, tf, date, date, destDir, opts...)
}

// DownloadOHLCByRange downloads the Parquet files that cover fromDate..toDate (YYYY/MM/DD, both
// inclusive, toDate not after today in Vietnam) into destDir and returns one OHLCFile per file,
// oldest first. tf must be 1m or 15m; use DownloadOHLCDailyHistory for 1d.
//
// The files are the server's whole weeks (1m) or months (15m) and so can hold days outside the
// range; the SDK does not trim them (see OHLCFile). A 1m range over two months is requested in
// several parts, one after the other. A file is downloaded once even when two parts both list it.
// No data in the range gives an empty slice and no error.
//
// It stops at the first failure and returns the error and no files; files finished before it
// stay on disk, so repeating the call without WithOverwrite(true) skips them and carries on.
// Wrong arguments give a *ssi.ValidationError before anything is sent or written.
func (s *Service) DownloadOHLCByRange(ctx context.Context, symbol string, tf Timeframe, fromDate, toDate, destDir string, opts ...DownloadOption) ([]OHLCFile, error) {
	o, err := newDownloadOptions(opts)
	if err != nil {
		return nil, err
	}
	spec, err := s.planRange(ctx, symbol, tf, fromDate, toDate, o)
	if err != nil {
		return nil, err
	}
	return s.runDownload(ctx, spec, destDir, o)
}

// DownloadOHLCByYear downloads the files of one calendar year: January 1 to December 31, or to
// today in Vietnam for the current year. A year after the current one is refused. See
// DownloadOHLCByRange.
func (s *Service) DownloadOHLCByYear(ctx context.Context, symbol string, tf Timeframe, year int, destDir string, opts ...DownloadOption) ([]OHLCFile, error) {
	o, err := newDownloadOptions(opts)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		return nil, ssi.NewValidationError("ctx must not be nil")
	}
	today := s.todayVN()
	if year < 1 || year > 9999 || year > today.Year() {
		return nil, ssi.NewValidationError(fmt.Sprintf("year must be between 1 and the current year (%d), got %d", today.Year(), year))
	}
	from := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC)
	if to.After(today) {
		to = today
	}
	spec, err := s.planChunks(symbol, tf, from, to, o)
	if err != nil {
		return nil, err
	}
	return s.runDownload(ctx, spec, destDir, o)
}

// DownloadOHLCDailyHistory downloads the single 1d file of a symbol: all of its daily history. No
// dates are sent. PeriodStart and PeriodEnd of the result are nil. The file grows each trading
// day, so pass WithOverwrite(true) to refresh a copy you already have.
func (s *Service) DownloadOHLCDailyHistory(ctx context.Context, symbol, destDir string, opts ...DownloadOption) ([]OHLCFile, error) {
	o, err := newDownloadOptions(opts)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		return nil, ssi.NewValidationError("ctx must not be nil")
	}
	sym, err := requireDownloadSymbol(symbol)
	if err != nil {
		return nil, err
	}
	return s.runDownload(ctx, downloadSpec{symbol: sym, tf: TimeframeDay1, daily: true}, destDir, o)
}

// ---- input checks (before anything is sent or written) ----

// echoText is text that is safe to put in an error message: at most 32 characters, anything outside
// printable ASCII shown as '?'.
func echoText(text string) string {
	const max = 32
	var b strings.Builder
	n := 0
	for _, r := range text {
		if n == max {
			b.WriteString("...")
			break
		}
		if r >= 0x20 && r <= 0x7e {
			b.WriteRune(r)
		} else {
			b.WriteByte('?')
		}
		n++
	}
	return b.String()
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// todayVN is the current date in Vietnam (UTC+7) at 00:00 UTC.
func (s *Service) todayVN() time.Time {
	v := s.clock().UTC().Add(vietnamOffset)
	return time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Service) wait(ctx context.Context, d time.Duration) error {
	if s.sleep != nil {
		return s.sleep(ctx, d)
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

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseDay parses exactly NNNN<sep>NN<sep>NN (ASCII digits only) as a real date, year 1 to 9999.
func parseDay(value string, sep byte, layout string) (time.Time, bool) {
	if len(value) != 10 || value[4] != sep || value[7] != sep ||
		!isDigits(value[0:4]) || !isDigits(value[5:7]) || !isDigits(value[8:10]) {
		return time.Time{}, false
	}
	t, err := time.Parse(layout, value)
	if err != nil || t.Year() < 1 || t.Year() > 9999 {
		return time.Time{}, false
	}
	return t, true
}

func requireDownloadDate(value, field string) (time.Time, error) {
	t, ok := parseDay(value, '/', requestDayLayout)
	if !ok {
		return time.Time{}, ssi.NewValidationError(fmt.Sprintf("%s must be a real date written YYYY/MM/DD, got '%s'", field, echoText(value)))
	}
	return t, nil
}

// requireDownloadSymbol accepts 1 to 12 ASCII letters/digits (nothing else, no Unicode, no
// trimming) and returns it upper-cased.
func requireDownloadSymbol(symbol string) (string, error) {
	ok := len(symbol) >= 1 && len(symbol) <= downloadMaxSymbolLen
	for i := 0; ok && i < len(symbol); i++ {
		c := symbol[i]
		ok = (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
	}
	if !ok {
		return "", ssi.NewValidationError(fmt.Sprintf("symbol must be 1 to %d ASCII letters or digits, got '%s'", downloadMaxSymbolLen, echoText(symbol)))
	}
	return strings.ToUpper(symbol), nil
}

func requireDownloadTimeframe(tf Timeframe) error {
	switch tf {
	case TimeframeMinute1, TimeframeMinute15:
		return nil
	case TimeframeDay1:
		return ssi.NewValidationError("timeframe 1d is not accepted here; use DownloadOHLCDailyHistory for the 1d file")
	}
	return ssi.NewValidationError(fmt.Sprintf("timeframe must be 1m or 15m, got '%s'", echoText(string(tf))))
}

// planRange checks the arguments of DownloadOHLCByRange / ByDate and splits the range.
func (s *Service) planRange(ctx context.Context, symbol string, tf Timeframe, fromDate, toDate string, o downloadOptions) (downloadSpec, error) {
	if ctx == nil {
		return downloadSpec{}, ssi.NewValidationError("ctx must not be nil")
	}
	if err := requireDownloadTimeframe(tf); err != nil {
		return downloadSpec{}, err
	}
	from, err := requireDownloadDate(fromDate, "fromDate")
	if err != nil {
		return downloadSpec{}, err
	}
	to, err := requireDownloadDate(toDate, "toDate")
	if err != nil {
		return downloadSpec{}, err
	}
	if from.After(to) {
		return downloadSpec{}, ssi.NewValidationError("fromDate must not be after toDate")
	}
	if to.After(s.todayVN()) {
		return downloadSpec{}, ssi.NewValidationError("toDate must not be after today (Vietnam time, UTC+7)")
	}
	return s.planChunks(symbol, tf, from, to, o)
}

// planChunks checks symbol and timeframe and splits [from, to] into data/file requests.
func (s *Service) planChunks(symbol string, tf Timeframe, from, to time.Time, o downloadOptions) (downloadSpec, error) {
	if err := requireDownloadTimeframe(tf); err != nil {
		return downloadSpec{}, err
	}
	sym, err := requireDownloadSymbol(symbol)
	if err != nil {
		return downloadSpec{}, err
	}
	spec := downloadSpec{symbol: sym, tf: tf}
	if tf == TimeframeMinute15 {
		spec.chunks = []dateChunk{{from: from, to: to}}
		return spec, nil
	}
	// 1m: the server accepts at most to <= from + 2 months per request.
	for cursor := from; !cursor.After(to); {
		end := addMonthsClamped(cursor, chunkMonths)
		if end.After(to) {
			end = to
		}
		spec.chunks = append(spec.chunks, dateChunk{from: cursor, to: end})
		if len(spec.chunks) > o.maxRequests {
			return downloadSpec{}, ssi.NewValidationError(fmt.Sprintf(
				"this range needs more than %d requests; narrow it or raise WithMaxRequests", o.maxRequests))
		}
		cursor = end.AddDate(0, 0, 1)
	}
	return spec, nil
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// addMonthsClamped adds calendar months; a day that does not exist in the target month becomes
// that month's last day (2025/12/31 + 2 months = 2026/02/28). It does not use time.AddDate, which
// would roll the day over into the next month.
func addMonthsClamped(d time.Time, months int) time.Time {
	idx := int(d.Month()) - 1 + months
	year := d.Year() + idx/12
	month := time.Month(idx%12 + 1)
	day := d.Day()
	if last := daysIn(year, month); day > last {
		day = last
	}
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// weekOf is the Monday-Sunday week that contains d.
func weekOf(d time.Time) (start, end time.Time) {
	back := (int(d.Weekday()) + 6) % 7
	start = d.AddDate(0, 0, -back)
	return start, start.AddDate(0, 0, 6)
}

// monthOf is the first and last day of the month that contains d.
func monthOf(d time.Time) (start, end time.Time) {
	start = time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start, time.Date(d.Year(), d.Month(), daysIn(d.Year(), d.Month()), 0, 0, 0, 0, time.UTC)
}

// ---- destination directory ----

func checkDestDirText(destDir string) error {
	if strings.TrimSpace(destDir) == "" {
		return ssi.NewValidationError("destDir is required and cannot be empty")
	}
	if strings.ContainsRune(destDir, 0) {
		return ssi.NewValidationError("destDir must not contain a NUL character")
	}
	return nil
}

func localFileError(message string) error {
	return ssi.NewSSIError(message, "", 0, nil)
}

// localInputError is a problem with the destination the caller chose (not a network or server
// failure): a *ssi.ValidationError.
func localInputError(message string) error {
	return ssi.NewValidationError(message)
}

// prepareDestDir makes destDir (and its parents) when missing, resolves it once to an absolute
// path with symbolic links followed, and checks that a file can be created in it, so a wrong
// directory fails before the first request.
func prepareDestDir(destDir string) (string, error) {
	abs, err := filepath.Abs(filepath.Clean(destDir))
	if err != nil {
		return "", ssi.NewValidationError("destDir is not a valid path")
	}
	switch info, serr := os.Stat(abs); {
	case serr == nil:
		if !info.IsDir() {
			return "", ssi.NewValidationError("destDir exists and is not a directory")
		}
	case errors.Is(serr, fs.ErrNotExist):
		if merr := os.MkdirAll(abs, 0o755); merr != nil {
			return "", localInputError("cannot create destDir")
		}
	default:
		return "", localInputError("cannot access destDir")
	}
	base, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", localInputError("cannot resolve destDir")
	}
	probe, probePath, err := createTemp(base, "write-check")
	if err != nil {
		return "", localInputError("destDir is not writable")
	}
	_ = probe.Close()
	_ = os.Remove(probePath)
	return base, nil
}

// createTemp creates ".{name}.{random}.part" inside base: new file only (O_EXCL, a symbolic link
// is never followed), owner read/write.
func createTemp(base, name string) (*os.File, string, error) {
	for i := 0; i < 5; i++ {
		var rnd [8]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, "", localFileError("cannot create a temporary file")
		}
		p := filepath.Join(base, "."+name+"."+hex.EncodeToString(rnd[:])+".part")
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return f, p, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, "", localFileError("cannot create a temporary file in destDir")
		}
	}
	return nil, "", localFileError("cannot create a temporary file in destDir")
}

// destPath joins base and a name the SDK built, and checks the result stays directly inside base:
// the name has no separator, drive, "..", NUL, and the resolved parent directory is base itself.
func destPath(base, name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, "/\\:\x00") || strings.Contains(name, "..") {
		return "", localFileError("refused an unsafe file name")
	}
	dest := filepath.Join(base, name)
	if filepath.Dir(dest) != base {
		return "", localFileError("refused a file path outside destDir")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return "", localFileError("refused a file path outside destDir")
	}
	pi, err1 := os.Stat(parent)
	bi, err2 := os.Stat(base)
	if err1 != nil || err2 != nil || !os.SameFile(pi, bi) {
		return "", localFileError("refused a file path outside destDir")
	}
	return dest, nil
}

// ---- the download itself ----

// fileName builds the name of the saved file from checked parts (never from the server's headers):
// 1m {SYMBOL}_1m_{ddMMyyyy}.parquet, 15m {SYMBOL}_15m_{MMyyyy}.parquet, 1d {SYMBOL}.parquet.
func fileName(spec downloadSpec, date time.Time) string {
	switch {
	case spec.daily:
		return spec.symbol + ".parquet"
	case spec.tf == TimeframeMinute1:
		return fmt.Sprintf("%s_1m_%02d%02d%04d.parquet", spec.symbol, date.Day(), int(date.Month()), date.Year())
	default:
		return fmt.Sprintf("%s_15m_%02d%04d.parquet", spec.symbol, int(date.Month()), date.Year())
	}
}

func unexpectedResponse(what string) error {
	return ssi.NewAPIError("unexpected response from the server: "+what, "", 0, nil)
}

// isNoData is the server's "nothing in this range": HTTP 400, code 400 and exactly this msg. Any
// other 400 (a different msg, a validator code) is a real error and never turns into "no files".
func isNoData(err error) bool {
	var ae *ssi.APIError
	if !errors.As(err, &ae) || ae.StatusCode != 400 || ae.Code != "400" {
		return false
	}
	msg, _ := ae.ResponseBody["msg"].(string)
	return strings.TrimSpace(msg) == noDataMsg
}

// parseFileList checks the data/file answer. A file whose date does not fit (not a real date, a 1m
// week that does not touch the asked range, a 15m date that is not the 1st, a 1d file with a
// date) makes the whole answer unusable: nothing is downloaded from it.
func parseFileList(spec downloadSpec, ch dateChunk, data map[string]interface{}) ([]fileEntry, error) {
	list, ok := data["files"].([]interface{})
	if !ok {
		return nil, unexpectedResponse("no file list")
	}
	if len(list) > maxFilesPerResponse {
		return nil, unexpectedResponse("file list is too long")
	}
	entries := make([]fileEntry, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, unexpectedResponse("bad file entry")
		}
		link, ok := m["dataLink"].(string)
		if !ok || link == "" {
			return nil, unexpectedResponse("file entry without a link")
		}
		e := fileEntry{link: link}
		if spec.daily {
			if m["date"] != nil {
				return nil, unexpectedResponse("the 1d file must not have a date")
			}
			entries = append(entries, e)
			continue
		}
		text, ok := m["date"].(string)
		if !ok {
			return nil, unexpectedResponse("file entry without a date")
		}
		day, ok := parseDay(text, '-', responseDayLayout)
		if !ok {
			return nil, unexpectedResponse("file entry with a bad date")
		}
		if spec.tf == TimeframeMinute1 {
			e.start, e.end = weekOf(day)
			if e.start.After(ch.to) || e.end.Before(ch.from) {
				return nil, unexpectedResponse("file outside the requested range")
			}
		} else {
			if day.Day() != 1 {
				return nil, unexpectedResponse("15m file date is not the first of a month")
			}
			e.start, e.end = monthOf(day)
		}
		e.date = text
		entries = append(entries, e)
	}
	return entries, nil
}

// fetchList asks data/file for one chunk (1d: no dates). The server's "no data" answer is an empty
// list, not an error.
func (s *Service) fetchList(ctx context.Context, spec downloadSpec, ch dateChunk) ([]fileEntry, error) {
	params := map[string]string{"symbol": spec.symbol, "timeFrame": string(spec.tf)}
	if !spec.daily {
		params["fromDate"] = ch.from.Format(requestDayLayout)
		params["toDate"] = ch.to.Format(requestDayLayout)
	}
	data, err := s.rest.Do(ctx, transport.Request{Method: "GET", Path: epDataFile, Params: params})
	if err != nil {
		if isNoData(err) {
			return nil, nil
		}
		marketLog.Error("Error listing OHLC files for symbol %s, timeframe %s: %v", spec.symbol, string(spec.tf), err)
		return nil, err
	}
	return parseFileList(spec, ch, data)
}

// relink asks for a fresh link to one file: data/file for exactly its first day (1d: no dates).
func (s *Service) relink(ctx context.Context, spec downloadSpec, e fileEntry) (string, error) {
	var ch dateChunk
	if !spec.daily {
		ch = dateChunk{from: e.start, to: e.start}
	}
	entries, err := s.fetchList(ctx, spec, ch)
	if err != nil {
		return "", err
	}
	for _, x := range entries {
		if x.date == e.date {
			return x.link, nil
		}
	}
	return "", unexpectedResponse("the file is no longer listed")
}

func (s *Service) runDownload(ctx context.Context, spec downloadSpec, destDir string, o downloadOptions) ([]OHLCFile, error) {
	if ctx == nil {
		return nil, ssi.NewValidationError("ctx must not be nil")
	}
	if err := checkDestDirText(destDir); err != nil {
		return nil, err
	}
	base, err := prepareDestDir(destDir)
	if err != nil {
		return nil, err
	}
	chunks := spec.chunks
	if spec.daily {
		chunks = []dateChunk{{}}
	}
	files := []OHLCFile{}
	seen := map[string]bool{}
	// Only for the DEBUG lines: the tags "segment i of N" and "file k of M" travel in the context.
	// M is the number of files of the segment being processed, without the files an earlier
	// segment already returned; k counts them from 1 within the segment.
	debug := marketLog.DebugEnabled()
	for ci, ch := range chunks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cctx := ctx
		if debug {
			cctx = httplog.WithSeg(ctx, ci+1, len(chunks))
		}
		entries, err := s.fetchList(cctx, spec, ch)
		if err != nil {
			return nil, err
		}
		total, fileSeq := 0, 0
		if debug {
			fresh := map[string]bool{}
			for _, e := range entries {
				if !seen[e.date] {
					fresh[e.date] = true
				}
			}
			total = len(fresh)
		}
		for _, e := range entries {
			// A week on the seam of two chunks is listed twice: it is downloaded once (its token
			// is single-use), and only the first listing counts.
			if seen[e.date] {
				continue
			}
			seen[e.date] = true
			fctx := cctx
			if debug {
				fileSeq++
				fctx = httplog.WithFile(cctx, fileSeq, total)
			}
			f, err := s.fetchFile(fctx, spec, e, base, o)
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}
	}
	sort.SliceStable(files, func(i, j int) bool {
		a, b := files[i].PeriodStart, files[j].PeriodStart
		switch {
		case a == nil || b == nil:
			return a == nil && b != nil
		default:
			return a.Before(*b)
		}
	})
	return files, nil
}

// destState looks at the target name without following a symbolic link.
func destState(dest string) (info fs.FileInfo, exists bool, err error) {
	info, err = os.Lstat(dest)
	if err == nil {
		return info, true, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return nil, false, localFileError("cannot inspect the destination file")
}

func notRegularError() error {
	return localInputError("the destination exists and is not a regular file")
}

// fetchFile downloads one listed file to its final name, with the retry rules of the spec.
func (s *Service) fetchFile(ctx context.Context, spec downloadSpec, e fileEntry, base string, o downloadOptions) (OHLCFile, error) {
	var day time.Time
	if !spec.daily {
		day, _ = parseDay(e.date, '-', responseDayLayout)
	}
	name := fileName(spec, day)
	dest, err := destPath(base, name)
	if err != nil {
		return OHLCFile{}, err
	}
	result := OHLCFile{Path: dest, Symbol: spec.symbol, Timeframe: spec.tf}
	if !spec.daily {
		st, en := e.start, e.end
		result.PeriodStart, result.PeriodEnd = &st, &en
	}

	info, exists, err := destState(dest)
	if err != nil {
		return OHLCFile{}, err
	}
	if exists {
		switch {
		case !o.overwrite && info.Mode().IsRegular():
			// Kept as is: no download, no download token spent.
			result.SizeBytes, result.AlreadyExisted = info.Size(), true
			return result, nil
		case !o.overwrite:
			return OHLCFile{}, notRegularError()
		case !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0:
			return OHLCFile{}, notRegularError()
		}
	}

	// One deadline for the whole file: every attempt, wait and new link of this file runs under
	// fctx. When it runs out the file fails for good (no retry, no new link). A cancel of the
	// caller's own ctx is returned as it is.
	fctx, cancelFile := context.WithTimeout(ctx, o.fileDeadline)
	defer cancelFile()
	fail := func(err error) error {
		if ctx.Err() == nil && fctx.Err() != nil {
			marketLog.Error("Download of %s stopped: the file time limit ran out", name)
			return ssi.NewAPIError("download of the file exceeded its time limit (WithFileDeadline)", "", 0, nil)
		}
		return err
	}

	link := e.link
	relinked := false
	for attempt := 1; ; attempt++ {
		size, existed, derr := s.downloadOnce(fctx, link, base, name, dest, o)
		if derr == nil {
			result.SizeBytes, result.AlreadyExisted = size, existed
			return result, nil
		}
		if ferr := fail(derr); ferr != derr {
			return OHLCFile{}, ferr
		}
		if attempt >= maxFileAttempts {
			marketLog.Error("Download of %s failed: %v", name, derr)
			return OHLCFile{}, derr
		}
		var (
			rl *ssi.RateLimitError
			fe *ssi.ForbiddenError
			di *transport.DownloadInterruptedError
			ae *ssi.APIError
		)
		switch {
		case errors.As(derr, &fe) && fe.Code == codeTokenDenied:
			// Wrong, expired or already used token: ask for a new link once.
			if relinked {
				return OHLCFile{}, derr
			}
			relinked = true
			if link, err = s.relink(fctx, spec, e); err != nil {
				return OHLCFile{}, fail(err)
			}
		case errors.As(derr, &rl) && rl.Code == codeDownloadBusy:
			// Too many parallel downloads (429, code 429212): the token is not spent yet, same
			// link after a wait. Any other 429 falls to the default branch and is final.
			waitMs := ssi.RateLimitDefaultWaitMs << uint(attempt-1)
			if rl.RetryAfterMs != nil && *rl.RetryAfterMs > 0 {
				waitMs = *rl.RetryAfterMs
			}
			if waitMs > ssi.RateLimitMaxWaitMs {
				return OHLCFile{}, derr
			}
			if err = s.wait(fctx, time.Duration(waitMs)*time.Millisecond); err != nil {
				return OHLCFile{}, fail(err)
			}
		case errors.As(derr, &di), errors.As(derr, &ae) && ae.StatusCode == 503 && ae.Code == codeTokenUnavailable:
			// A broken transfer, or the server could not tell whether the token was used: the old
			// link may be spent, so ask for a new one after a backoff.
			if err = s.wait(fctx, retryBackoffBase<<uint(attempt-1)); err != nil {
				return OHLCFile{}, fail(err)
			}
			if link, err = s.relink(fctx, spec, e); err != nil {
				return OHLCFile{}, fail(err)
			}
		default:
			return OHLCFile{}, derr
		}
	}
}

// downloadOnce downloads link into a temporary file inside base and moves it to dest. The
// temporary file is always removed on the way out, so nothing half written is left behind.
// existed is true when overwrite is off and a file appeared at dest in the meantime (kept).
func (s *Service) downloadOnce(ctx context.Context, link, base, name, dest string, o downloadOptions) (size int64, existed bool, err error) {
	tmp, tmpPath, err := createTemp(base, name)
	if err != nil {
		return 0, false, err
	}
	closed := false
	defer func() {
		if !closed {
			_ = tmp.Close()
		}
		_ = os.Remove(tmpPath)
	}()

	n, err := s.rest.Download(ctx, link, transport.DownloadOptions{
		MaxBytes: o.maxFileBytes,
		Deadline: o.fileDeadline,
	}, tmp)
	if err != nil {
		return 0, false, err
	}
	if err := tmp.Sync(); err != nil {
		return 0, false, localFileError("failed to flush the downloaded file")
	}
	closed = true
	if err := tmp.Close(); err != nil {
		return 0, false, localFileError("failed to close the downloaded file")
	}

	if o.overwrite {
		// Replaces the old file, or a symbolic link at that name (not what the link points to).
		if err := os.Rename(tmpPath, dest); err != nil {
			return 0, false, localFileError("failed to move the downloaded file into place")
		}
		return n, false, nil
	}
	// Overwrite is off: never replace. A hard link fails if the name is taken; where links are not
	// supported fall back to a check followed by a rename.
	lerr := os.Link(tmpPath, dest)
	if lerr == nil {
		return n, false, nil
	}
	info, exists, serr := destState(dest)
	if serr != nil {
		return 0, false, serr
	}
	if exists {
		if !info.Mode().IsRegular() {
			return 0, false, notRegularError()
		}
		return info.Size(), true, nil
	}
	if errors.Is(lerr, fs.ErrExist) {
		return 0, false, localFileError("failed to move the downloaded file into place")
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return 0, false, localFileError("failed to move the downloaded file into place")
	}
	return n, false, nil
}
