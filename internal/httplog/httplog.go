// Package httplog builds the DEBUG lines of the REST client: one request line and one response line
// for every HTTP call. Everything that can carry a secret is masked here, BEFORE the text is handed
// to any logger or formatter. The code never recurses on untrusted data and runs in time linear in
// the input; any failure ends in a fixed "unable to log" text, never in a raw value.
package httplog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	redacted    = "[redacted]"
	failBody    = "[redacted: unable to log body]"
	failHeaders = "[redacted: unable to log headers]"
	failQuery   = "[redacted: unable to log query]"
	authBody    = "[redacted: auth body]"
	bearerWord  = "Bearer"

	// maxField bounds the text of a body, a query and a header block (UTF-8 bytes, after masking).
	maxField = 4096
	// maxHeaders is the most headers one block may hold; a block with more is not logged. A real
	// message has a few dozen at most, and 256 names already fill maxField.
	maxHeaders = 256
	// maxBody is the largest body that is masked; a bigger one is not looked at.
	maxBody = 4 << 20
	// maxDepth is the deepest JSON nesting that is masked; a deeper one is not logged.
	maxDepth = 64
	// budget is the time one line may take to build; over it the field fails closed.
	budget = 250 * time.Millisecond

	authPrefix  = "/api/v3/auth/"
	tradingPath = "/api/v3/trading/"
)

var errBudget = errors.New("httplog: time budget exceeded")

// Key classes.
const (
	kindNone = iota
	kindFull
	kindAccount
)

// fullKeyParts: a key (case, "_", "-" and spaces ignored) that contains one of these is masked
// completely. The match is on a substring on purpose: it may mask a little too much, never too little.
var fullKeyParts = []string{
	"password", "passwd", "pwd", "secret", "token", "key", "signature", "otp", "pin", "session",
	"authorization", "cookie", "datalink", "transactionid", "credential",
	"clientid", "deviceid", "username",
	"idnumber", "identity", "idcard", "passport", "cccd", "cmnd", "citizenid",
}

// plainKeys are exact (normalized) names that contain a sensitive word but are not secret.
var plainKeys = map[string]bool{"tokentype": true}

// accountKeys are the (normalized) names of an account number: masked but for the last 3 characters.
var accountKeys = map[string]bool{
	"account": true, "accountno": true, "accountnumber": true, "accountnum": true, "accountid": true,
	"accountcode": true, "accno": true, "acctno": true, "custody": true, "custodycode": true,
	"custodyid": true, "custodyno": true, "subaccount": true, "subaccountno": true,
}

// safeHeaders are the only headers whose value is shown (after the pattern masking). Any other
// header shows its name and "[redacted]".
var safeHeaders = map[string]bool{
	"content-type": true, "content-length": true, "content-encoding": true, "accept": true,
	"accept-language": true, "accept-encoding": true, "user-agent": true, "retry-after": true,
	"x-ratelimit-limit": true, "x-ratelimit-remaining": true, "date": true, "cache-control": true,
	"x-request-id": true, "x-correlation-id": true, "x-trace-id": true, "traceparent": true,
	"request-id": true, "x-amzn-requestid": true, "x-amzn-trace-id": true,
}

// ---------------------------------------------------------------------------------------------
// Tags carried by the context: the segment, the file and the attempt counter of one download.

type ctxKey struct{}

type tags struct {
	seg, segN       int
	file, fileN     int
	hasSeg, hasFile bool
	tries           *atomic.Int32
}

func tagsOf(ctx context.Context) tags {
	if ctx == nil {
		return tags{}
	}
	t, _ := ctx.Value(ctxKey{}).(tags)
	return t
}

// WithSeg marks the requests made under the result as listing segment i of n (a new attempt counter).
func WithSeg(ctx context.Context, i, n int) context.Context {
	t := tagsOf(ctx)
	t.seg, t.segN, t.hasSeg, t.hasFile = i, n, true, false
	t.tries = new(atomic.Int32)
	return context.WithValue(ctx, ctxKey{}, t)
}

// WithFile marks the requests made under the result as file k of m (m <= 0: total not known yet),
// with a new attempt counter that follows the downloads and the new links of that file.
func WithFile(ctx context.Context, k, m int) context.Context {
	t := tagsOf(ctx)
	t.file, t.fileN, t.hasFile = k, m, true
	t.tries = new(atomic.Int32)
	return context.WithValue(ctx, ctxKey{}, t)
}

// WithTries adds an attempt counter when the context has none (retries of one call count together).
func WithTries(ctx context.Context) context.Context {
	t := tagsOf(ctx)
	if t.tries != nil {
		return ctx
	}
	t.tries = new(atomic.Int32)
	return context.WithValue(ctx, ctxKey{}, t)
}

// ---------------------------------------------------------------------------------------------
// Trace: the lines of one HTTP send.

// Trace builds the request line and the response line of one send. Begin it just before sending.
type Trace struct {
	method, path string
	tg           tags
	try          int
	start        time.Time
	download     bool
	auth         bool
}

// Begin starts a trace. download is true for the file download step (metadata only).
func Begin(ctx context.Context, method, path string, download bool) *Trace {
	t := &Trace{method: method, path: path, tg: tagsOf(ctx), try: 1, start: time.Now(), download: download}
	if t.tg.tries != nil {
		t.try = int(t.tg.tries.Add(1))
	}
	t.auth = strings.HasPrefix(path, authPrefix)
	return t
}

type clock struct {
	dl time.Time
	n  int
}

func newClock() *clock { return &clock{dl: time.Now().Add(budget)} }

// over is true once the time budget is spent; it looks at the time every 256 calls.
func (c *clock) over() bool {
	c.n++
	return c.n&255 == 0 && time.Now().After(c.dl)
}

func (t *Trace) head(b *strings.Builder, ck *clock, arrow string) {
	b.WriteString(arrow)
	b.WriteByte(' ')
	tag := ""
	if t.tg.hasSeg {
		tag += "[seg " + strconv.Itoa(t.tg.seg) + "/" + strconv.Itoa(t.tg.segN) + "]"
	}
	if t.tg.hasFile {
		m := "?"
		if t.tg.fileN > 0 {
			m = strconv.Itoa(t.tg.fileN)
		}
		tag += "[file " + strconv.Itoa(t.tg.file) + "/" + m + "]"
	}
	if tag != "" {
		b.WriteString(tag + " ")
	}
	b.WriteString(safeWord(t.method, 16))
	b.WriteByte(' ')
	p, err := redactText(pathOnly(t.path), ck)
	if err != nil {
		p = redacted
	}
	b.WriteString(truncate(p, maxField))
}

func (t *Trace) tail(b *strings.Builder) {
	if t.try >= 2 {
		b.WriteString(" try=" + strconv.Itoa(t.try))
	}
}

// RequestLine is the line to print BEFORE the request is sent. It never panics and returns ""
// when the line itself cannot be built.
func (t *Trace) RequestLine(rawQuery string, h http.Header, body []byte) (line string) {
	defer func() {
		if recover() != nil {
			line = ""
		}
	}()
	ck := newClock()
	var b strings.Builder
	t.head(&b, ck, "-->")
	if t.download {
		b.WriteString(" query=- headers={} body=- size=0")
		t.tail(&b)
		return b.String()
	}
	b.WriteString(" query=" + queryField(rawQuery, ck))
	b.WriteString(" headers=" + headersField(h, ck))
	b.WriteString(" body=" + t.bodyField(body, h.Get("Content-Type"), true, ck))
	b.WriteString(" size=" + strconv.Itoa(len(body)))
	t.tail(&b)
	return b.String()
}

// ResponseLine is the line to print once the body was read.
func (t *Trace) ResponseLine(status int, h http.Header, body []byte) (line string) {
	defer func() {
		if recover() != nil {
			line = ""
		}
	}()
	ck := newClock()
	var b strings.Builder
	t.head(&b, ck, "<--")
	b.WriteString(" status=" + strconv.Itoa(status) + " ms=" + strconv.FormatInt(time.Since(t.start).Milliseconds(), 10))
	b.WriteString(" size=" + strconv.Itoa(len(body)))
	b.WriteString(" headers=" + headersField(h, ck))
	b.WriteString(" body=" + t.bodyField(body, h.Get("Content-Type"), false, ck))
	t.tail(&b)
	return b.String()
}

// DownloadResponseLine is the response line of the file download: no header, no body, no link.
func (t *Trace) DownloadResponseLine(status int, size int64) (line string) {
	defer func() {
		if recover() != nil {
			line = ""
		}
	}()
	var b strings.Builder
	t.head(&b, newClock(), "<--")
	b.WriteString(" status=" + strconv.Itoa(status) + " ms=" + strconv.FormatInt(time.Since(t.start).Milliseconds(), 10))
	b.WriteString(" size=" + strconv.FormatInt(size, 10))
	t.tail(&b)
	return b.String()
}

// FailureLine is the response line of a call that got no response. Only a short fixed kind is shown,
// never the text of the error (it can hold the URL).
func (t *Trace) FailureLine(kind string) (line string) {
	defer func() {
		if recover() != nil {
			line = ""
		}
	}()
	var b strings.Builder
	t.head(&b, newClock(), "<--")
	b.WriteString(" error=" + strings.ReplaceAll(safeWord(kind, 32), " ", "_") + " ms=" + strconv.FormatInt(time.Since(t.start).Milliseconds(), 10))
	t.tail(&b)
	return b.String()
}

// ---------------------------------------------------------------------------------------------
// Fields.

func pathOnly(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		return p[:i]
	}
	return p
}

// safeWord keeps a short token of safe characters (method, failure kind).
func safeWord(s string, max int) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < max; i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == ' ' {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func queryField(raw string, ck *clock) (out string) {
	if raw == "" {
		return "-"
	}
	defer func() {
		if recover() != nil {
			out = `"` + failQuery + `"`
		}
	}()
	if len(raw) > maxBody {
		return `"` + failQuery + `"`
	}
	dec, err := url.QueryUnescape(raw)
	if err != nil {
		dec = raw
	}
	s, err := redactText(dec, ck)
	if err != nil {
		return `"` + failQuery + `"`
	}
	return `"` + string(appendQuoted(nil, truncate(s, maxField))) + `"`
}

func headersField(h http.Header, ck *clock) (out string) {
	defer func() {
		if recover() != nil {
			out = failHeaders
		}
	}()
	if len(h) == 0 {
		return "{}"
	}
	if len(h) > maxHeaders {
		// Sorting and masking a block this large is not bounded by the time budget.
		return failHeaders
	}
	names := make([]string, 0, len(h))
	for k := range h {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := strings.ToLower(names[i]), strings.ToLower(names[j])
		if a != b {
			return a < b
		}
		return names[i] < names[j]
	})
	buf := []byte{'{'}
	for i, name := range names {
		if ck.over() {
			return failHeaders
		}
		if i > 0 {
			buf = append(buf, ',')
		}
		shown, err := redactText(name, ck)
		if err != nil {
			return failHeaders
		}
		if len(shown) > 128 {
			shown = shown[:128]
		}
		buf = append(buf, '"')
		buf = appendQuoted(buf, shown)
		buf = append(buf, '"', ':')
		lname := strings.ToLower(name)
		vals := h[name]
		var val string
		switch {
		case lname == "authorization" || lname == "proxy-authorization":
			val = redacted
			if len(vals) > 0 && len(vals[0]) > len(bearerWord) && equalFold(normalize(vals[0])[:len(bearerWord)], bearerWord) {
				val = bearerWord + " " + redacted
			}
		case safeHeaders[lname]:
			v, err := redactText(strings.Join(vals, ", "), ck)
			if err != nil {
				return failHeaders
			}
			val = v
		default:
			val = redacted
		}
		buf = append(buf, '"')
		buf = appendQuoted(buf, val)
		buf = append(buf, '"')
	}
	buf = append(buf, '}')
	return truncate(string(buf), maxField)
}

func (t *Trace) bodyField(body []byte, contentType string, request bool, ck *clock) (out string) {
	defer func() {
		if recover() != nil {
			out = failBody
		}
	}()
	if len(body) == 0 {
		return "-"
	}
	if t.auth {
		return authBody
	}
	if len(body) > maxBody {
		return "[body skipped: " + strconv.Itoa(len(body)) + " bytes]"
	}
	if isBinary(contentType) {
		return "[binary " + strconv.Itoa(len(body)) + " bytes]"
	}
	var s string
	var err error
	body = bytes.TrimPrefix(body, []byte("\xEF\xBB\xBF"))
	trim := bytes.TrimLeft(body, " \t\r\n")
	looksJSON := len(trim) > 0 && (trim[0] == '{' || trim[0] == '[')
	if looksJSON || strings.Contains(strings.ToLower(contentType), "json") {
		if depthExceeded(trim, maxDepth) {
			return failBody
		}
		maskCode := request && strings.HasPrefix(t.path, tradingPath)
		s, err = redactJSON(body, ck, maskCode)
		if err != nil && err != errBudget {
			// A body that claims to be JSON but does not parse cannot be masked by structure. It is
			// shown (text masking) only when it names nothing sensitive; otherwise it is not shown.
			if maskCode || mentionsSensitive(string(body), ck) {
				return failBody
			}
			s, err = redactText(string(body), ck)
		}
	} else {
		s, err = redactText(string(body), ck)
	}
	if err != nil {
		return failBody
	}
	return truncate(s, maxField)
}

func isBinary(contentType string) bool {
	ct := strings.ToLower(contentType)
	if ct == "" {
		return false
	}
	return !(strings.Contains(ct, "json") || strings.HasPrefix(ct, "text/") || strings.Contains(ct, "xml") ||
		strings.Contains(ct, "x-www-form-urlencoded"))
}

// truncate cuts s to max bytes at a character boundary and says how much was cut.
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + " [truncated " + strconv.Itoa(len(s)-cut) + " bytes]"
}

// appendQuoted writes s escaped for a double-quoted field. Control characters never reach here:
// the text was normalized first.
func appendQuoted(dst []byte, s string) []byte {
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			dst = append(dst, '\\')
		}
		dst = append(dst, s[i])
	}
	return dst
}

// depthExceeded counts the nesting of {} and [] in one pass (strings skipped), no recursion.
func depthExceeded(b []byte, max int) bool {
	depth := 0
	inStr, esc := false, false
	for _, c := range b {
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
			if depth > max {
				return true
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return false
}

// ---------------------------------------------------------------------------------------------
// Key classes.

func normKey(name string) string {
	b := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '_' || c == '-' || c == ' ':
		case c >= 'A' && c <= 'Z':
			b = append(b, c+('a'-'A'))
		default:
			b = append(b, c)
		}
	}
	return string(b)
}

func classify(name string) int {
	n := normKey(name)
	if plainKeys[n] {
		return kindNone
	}
	if accountKeys[n] {
		return kindAccount
	}
	for _, p := range fullKeyParts {
		if strings.Contains(n, p) {
			return kindFull
		}
	}
	return kindNone
}

// ---------------------------------------------------------------------------------------------
// JSON: one token at a time with an explicit stack (the depth was checked before).

type frame struct {
	obj, expectKey bool
	n              int
}

func redactJSON(body []byte, ck *clock, maskCode bool) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	out := make([]byte, 0, len(body)+16)
	var stack []frame
	kind := kindNone
	closeValue := func() {
		if n := len(stack); n > 0 && stack[n-1].obj {
			stack[n-1].expectKey = true
		}
	}
	for {
		if ck.over() {
			return "", errBudget
		}
		tok, err := dec.Token()
		if err == io.EOF {
			if len(stack) > 0 {
				return "", errors.New("httplog: unterminated JSON")
			}
			break
		}
		if err != nil {
			return "", err
		}
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			if len(stack) == 0 {
				return "", errors.New("httplog: unbalanced JSON")
			}
			stack = stack[:len(stack)-1]
			out = append(out, byte(d))
			closeValue()
			continue
		}
		inValue := false
		if len(stack) == 0 && len(out) > 0 {
			out = append(out, ' ') // several values in a row (one per line)
		}
		if n := len(stack); n > 0 {
			top := &stack[n-1]
			if top.obj && top.expectKey {
				key, _ := tok.(string)
				if top.n > 0 {
					out = append(out, ',')
				}
				top.n++
				shown, err := redactText(key, ck)
				if err != nil {
					return "", err
				}
				out = append(out, '"')
				out = appendQuoted(out, shown)
				out = append(out, '"', ':')
				top.expectKey = false
				kind = classify(key)
				if kind == kindNone && maskCode && normKey(key) == "code" {
					kind = kindFull
				}
				continue
			}
			if top.obj {
				inValue = true
			} else {
				if top.n > 0 {
					out = append(out, ',')
				}
				top.n++
			}
		}
		k := kindNone
		if inValue {
			k, kind = kind, kindNone
		}
		switch t := tok.(type) {
		case json.Delim:
			if k != kindNone {
				for depth := 1; depth > 0; {
					if ck.over() {
						return "", errBudget
					}
					tk, err := dec.Token()
					if err != nil {
						return "", err
					}
					if d, ok := tk.(json.Delim); ok {
						if d == '{' || d == '[' {
							depth++
						} else {
							depth--
						}
					}
				}
				out = append(out, `"`+redacted+`"`...)
				closeValue()
			} else {
				stack = append(stack, frame{obj: t == '{', expectKey: t == '{'})
				out = append(out, byte(t))
			}
			continue
		case string:
			switch k {
			case kindFull:
				out = append(out, `"`+redacted+`"`...)
			case kindAccount:
				out = append(out, '"')
				out = appendQuoted(out, string(maskAccount(normalize(t))))
				out = append(out, '"')
			default:
				shown, err := redactText(t, ck)
				if err != nil {
					return "", err
				}
				out = append(out, '"')
				out = appendQuoted(out, shown)
				out = append(out, '"')
			}
		case json.Number:
			switch k {
			case kindNone:
				out = append(out, t.String()...)
			case kindAccount:
				out = append(out, '"')
				out = appendQuoted(out, string(maskAccount([]byte(t.String()))))
				out = append(out, '"')
			default:
				out = append(out, `"`+redacted+`"`...)
			}
		case bool:
			if k != kindNone {
				out = append(out, `"`+redacted+`"`...)
			} else {
				out = strconv.AppendBool(out, t)
			}
		case nil:
			if k != kindNone {
				out = append(out, `"`+redacted+`"`...)
			} else {
				out = append(out, "null"...)
			}
		}
		closeValue()
	}
	return string(out), nil
}

// ---------------------------------------------------------------------------------------------
// Text masking: one left-to-right pass.

func normalize(s string) []byte {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c < 0x20 || c == 0x7f {
				out = append(out, ' ')
			} else {
				out = append(out, c)
			}
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case r == utf8.RuneError && n == 1:
			out = utf8.AppendRune(out, utf8.RuneError)
		case unicode.Is(unicode.Cf, r):
		case unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Zs, r):
			out = append(out, ' ')
		default:
			out = utf8.AppendRune(out, r)
		}
	}
	return out
}

// maxLayers is how many layers of escaping (\uXXXX, \", %XX ...) are peeled off before a second scan.
const maxLayers = 3

// redactText masks the text. When the text holds escapes, a decoded copy is scanned as well and is
// used only if that scan finds more sensitive values than the scan of the text as it is.
func redactText(s string, ck *clock) (string, error) {
	in := normalize(s)
	sc := &scan{in: in, ck: ck}
	sc.out = make([]byte, 0, len(in)+16)
	if err := sc.run(); err != nil {
		return "", err
	}
	if dec, changed := decodeLayers(in, maxLayers); changed {
		s2 := &scan{in: normalize(string(dec)), ck: ck}
		s2.out = make([]byte, 0, len(s2.in)+16)
		if err := s2.run(); err != nil {
			return "", err
		}
		if s2.hits > sc.hits {
			return string(s2.out), nil
		}
	}
	return string(sc.out), nil
}

// decodeLayers peels off up to max layers of escaping; it reports whether anything changed.
func decodeLayers(b []byte, max int) ([]byte, bool) {
	changed := false
	for l := 0; l < max; l++ {
		d, ok := decodeOnce(b)
		if !ok {
			break
		}
		b, changed = d, true
	}
	return b, changed
}

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// hexRune reads exactly len(h) hex digits.
func hexRune(h []byte) (rune, bool) {
	var r rune
	for _, c := range h {
		v := hexVal(c)
		if v < 0 {
			return 0, false
		}
		r = r<<4 | rune(v)
	}
	return r, true
}

// decodeOnce undoes one layer of: \uXXXX (with surrogate pairs), \xNN, \" \' \\ \/, \n \r \t (as a
// space), %XX and %uXXXX. One pass, no recursion.
func decodeOnce(b []byte) ([]byte, bool) {
	if bytes.IndexByte(b, '\\') < 0 && bytes.IndexByte(b, '%') < 0 {
		return b, false
	}
	out := make([]byte, 0, len(b))
	changed := false
	for i := 0; i < len(b); {
		c := b[i]
		if c == '\\' && i+1 < len(b) {
			switch d := b[i+1]; d {
			case 'u':
				if i+6 <= len(b) {
					if r, ok := hexRune(b[i+2 : i+6]); ok {
						n := 6
						if r >= 0xD800 && r < 0xDC00 && i+12 <= len(b) && b[i+6] == '\\' && b[i+7] == 'u' {
							if r2, ok2 := hexRune(b[i+8 : i+12]); ok2 && r2 >= 0xDC00 && r2 < 0xE000 {
								r, n = 0x10000+(r-0xD800)<<10+(r2-0xDC00), 12
							}
						}
						out = utf8.AppendRune(out, r)
						i, changed = i+n, true
						continue
					}
				}
			case 'x':
				if i+4 <= len(b) {
					if r, ok := hexRune(b[i+2 : i+4]); ok {
						out = utf8.AppendRune(out, r)
						i, changed = i+4, true
						continue
					}
				}
			case '"', '\'', '\\', '/':
				out = append(out, d)
				i, changed = i+2, true
				continue
			case 'n', 'r', 't', 'b', 'f', 'v':
				out = append(out, ' ')
				i, changed = i+2, true
				continue
			}
		} else if c == '%' {
			if i+3 <= len(b) {
				if hi, lo := hexVal(b[i+1]), hexVal(b[i+2]); hi >= 0 && lo >= 0 {
					out = append(out, byte(hi<<4|lo))
					i, changed = i+3, true
					continue
				}
			}
			if i+6 <= len(b) && (b[i+1] == 'u' || b[i+1] == 'U') {
				if r, ok := hexRune(b[i+2 : i+6]); ok {
					out = utf8.AppendRune(out, r)
					i, changed = i+6, true
					continue
				}
			}
		}
		out = append(out, c)
		i++
	}
	return out, changed
}

// sensitiveWords: a body that does not parse and holds one of these (after the same normalizing as a
// key: lower case, no "_", "-" or space) is not shown.
var sensitiveWords = append(append([]string{}, fullKeyParts...), "account", "custody", "accno", "acctno", "bearer")

func compactLower(b []byte) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		switch {
		case c == '_' || c == '-' || c == ' ':
		case c >= 'A' && c <= 'Z':
			out = append(out, c+('a'-'A'))
		default:
			out = append(out, c)
		}
	}
	return string(out)
}

// mentionsSensitive reports whether the text, as it is or with its escapes undone, names something
// sensitive. It errs on the side of true.
func mentionsSensitive(s string, ck *clock) bool {
	in := normalize(s)
	cands := []string{compactLower(in)}
	if dec, changed := decodeLayers(in, maxLayers); changed {
		cands = append(cands, compactLower(normalize(string(dec))))
	}
	for _, c := range cands {
		for _, w := range sensitiveWords {
			if time.Now().After(ck.dl) || strings.Contains(c, w) {
				return true
			}
		}
	}
	return false
}

type scan struct {
	in, out []byte
	ck      *clock
	hits    int // sensitive values masked so far
}

func isRunChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.'
}

func isQuote(c byte) bool { return c == '"' || c == '\'' }

func isValueEnd(c byte) bool {
	switch c {
	case '&', ' ', '"', '\'', ';', ',', ')', '}', ']':
		return true
	}
	return false
}

func isURLEnd(c byte) bool {
	switch c {
	case ' ', '"', '\'', '<', '>':
		return true
	}
	return false
}

func lower(c byte) byte {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func equalFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := 0; i < len(b); i++ {
		if lower(b[i]) != lower(s[i]) {
			return false
		}
	}
	return true
}

func hasPrefixFold(b []byte, s string) bool {
	return len(b) >= len(s) && equalFold(b[:len(s)], s)
}

func (s *scan) run() error {
	in := s.in
	n := len(in)
	for i := 0; i < n; {
		if s.ck.over() {
			return errBudget
		}
		if !isRunChar(in[i]) {
			s.out = append(s.out, in[i])
			i++
			continue
		}
		j := i
		for j < n && isRunChar(in[j]) {
			j++
		}
		i = s.handleRun(i, j)
	}
	return nil
}

// handleRun deals with one run of word characters and returns where the scan goes on.
func (s *scan) handleRun(i, j int) int {
	in := s.in
	run := in[i:j]
	if equalFold(run, "http") || equalFold(run, "https") {
		if k := schemeEnd(in, j); k > 0 {
			return s.link(i, k)
		}
	}
	if equalFold(run, bearerWord) {
		if e, ok := s.bearer(i, j); ok {
			return e
		}
	}
	if isJWT(run) {
		s.hits++
		s.out = append(s.out, redacted...)
		return j
	}
	s.out = append(s.out, run...)
	name := run[bytes.LastIndexByte(run, '.')+1:]
	if len(name) == 0 {
		return j
	}
	return s.nameValue(string(name), j)
}

func schemeEnd(in []byte, j int) int {
	rest := in[j:]
	switch {
	case bytes.HasPrefix(rest, []byte("://")):
		return j + 3
	case bytes.HasPrefix(rest, []byte(`:\/\/`)):
		return j + 5
	case hasPrefixFold(rest, "%3a%2f%2f"):
		return j + 9
	}
	return 0
}

// link copies a URL without its user info, query and fragment.
func (s *scan) link(i, k int) int {
	in := s.in
	e := k
	for e < len(in) && !isURLEnd(in[e]) {
		e++
	}
	region := in[k:e]
	m := len(region)
	for x := 0; x < len(region); x++ {
		c := region[x]
		if c == '?' || c == '#' {
			m = x
			break
		}
		if c == '%' && x+2 < len(region) &&
			(region[x+1] == '3' && (region[x+2] == 'F' || region[x+2] == 'f') || region[x+1] == '2' && region[x+2] == '3') {
			m = x
			break
		}
	}
	auth := region[:m]
	if x := bytes.IndexAny(auth, `/\`); x >= 0 {
		auth = auth[:x]
	}
	s.out = append(s.out, in[i:k]...)
	if at := bytes.LastIndexByte(auth, '@'); at >= 0 {
		s.hits++
		s.out = append(s.out, redacted+"@"...)
		s.out = append(s.out, region[at+1:m]...)
	} else {
		s.out = append(s.out, region[:m]...)
	}
	if m < len(region) {
		s.hits++
		s.out = append(s.out, "?"+redacted...)
	}
	return e
}

// sepAt is the length of a separator at p that may stand between "Bearer" and its token: a space,
// : = a quote, a backslash, "+", or the URL forms %20 %2B %2520 %252B (any case).
func sepAt(in []byte, p int) int {
	switch in[p] {
	case ' ', ':', '=', '"', '\'', '\\', '+':
		return 1
	case '%':
		rest := in[p:]
		if hasPrefixFold(rest, "%2520") || hasPrefixFold(rest, "%252b") {
			return 5
		}
		if hasPrefixFold(rest, "%20") || hasPrefixFold(rest, "%2b") {
			return 3
		}
	}
	return 0
}

// bearer masks "Bearer <token>" (also repeated, and with : = quotes, spaces, + or %20 between).
func (s *scan) bearer(i, j int) (int, bool) {
	in := s.in
	n := len(in)
	p, end := j, -1
	for {
		q := p
		for q < n {
			l := sepAt(in, q)
			if l == 0 {
				break
			}
			q += l
		}
		if q == p {
			break
		}
		e := q
		for e < n && !isValueEnd(in[e]) {
			e++
		}
		if e == q {
			break
		}
		end = e
		if !equalFold(in[q:e], bearerWord) {
			break
		}
		p = e
	}
	if end < 0 {
		return 0, false
	}
	s.hits++
	s.out = append(s.out, in[i:j]...)
	s.out = append(s.out, " "+redacted...)
	return end, true
}

// isJWT: three consecutive dot-separated parts of 8 or more characters each.
func isJWT(run []byte) bool {
	consec, start := 0, 0
	for k := 0; k <= len(run); k++ {
		if k == len(run) || run[k] == '.' {
			if k-start >= 8 {
				consec++
				if consec >= 3 {
					return true
				}
			} else {
				consec = 0
			}
			start = k + 1
		}
	}
	return false
}

// skipPad skips what may stand between a name and its value: spaces, ":" and "=" (when seps is true), "," (when
// commas is true) and short /* */ comments. The comment scan looks at most 64 bytes ahead.
func skipPad(in []byte, q int, seps, commas bool) int {
	n := len(in)
	for q < n {
		switch {
		case in[q] == ' ' || seps && (in[q] == ':' || in[q] == '=') || commas && in[q] == ',':
			q++
		case in[q] == '/' && q+1 < n && in[q+1] == '*':
			lim := q + 66
			if lim > n {
				lim = n
			}
			e := bytes.Index(in[q+2:lim], []byte("*/"))
			if e < 0 {
				return q
			}
			q += 2 + e + 2
		default:
			return q
		}
	}
	return q
}

// junkSep is the position of a ":" or "=" that follows a name after commas or comments (not plain
// spaces), or -1.
func junkSep(in []byte, p int) int {
	if r := skipPad(in, p, false, true); r < len(in) && (in[r] == ':' || in[r] == '=') {
		return r
	}
	return -1
}

// nameValue looks after a word for a separator (= : %3D, quotes and spaces allowed) and masks the
// value when the word names a sensitive field. The word itself was already copied.
func (s *scan) nameValue(name string, j int) int {
	in := s.in
	n := len(in)
	p := j
	if p+1 < n && in[p] == '\\' && isQuote(in[p+1]) {
		p += 2
	} else if p < n && isQuote(in[p]) {
		p++
	}
	q := p
	for q < n && in[q] == ' ' {
		q++
	}
	kind := kindNone
	switch {
	case q < n && (in[q] == '=' || in[q] == ':'):
		q++
	case q+2 < n && in[q] == '%' && in[q+1] == '3' && (in[q+2] == 'D' || in[q+2] == 'd'):
		q += 3
	case p > j && q < n && isQuote(in[q]) && classify(name) != kindNone:
		// A quoted name straight followed by a quoted value, no separator at all.
	case junkSep(in, p) > q:
		q = junkSep(in, p) + 1
	default:
		// No separator: an account word followed by a space and a token with a digit.
		if p == j && q > p && q < n && len(name) >= 3 && len(name) <= 20 && accountKeys[normKey(name)] {
			e := q
			digit := false
			for e < n && !isValueEnd(in[e]) {
				digit = digit || (in[e] >= '0' && in[e] <= '9')
				e++
			}
			if digit {
				s.hits++
				s.out = append(s.out, in[j:q]...)
				s.out = append(s.out, maskAccount(in[q:e])...)
				return e
			}
		}
		return j
	}
	kind = classify(name)
	if kind == kindNone {
		return j
	}
	q = skipPad(in, q, true, false)
	vs := q
	var quote byte
	escOpen := false
	switch {
	case vs+1 < n && in[vs] == '\\' && isQuote(in[vs+1]):
		quote, escOpen = in[vs+1], true
		vs += 2
	case vs < n && isQuote(in[vs]):
		quote = in[vs]
		vs++
	}
	ve := vs
	if quote != 0 {
		for ve < n {
			if in[ve] == quote {
				if escOpen || ve == vs || in[ve-1] != '\\' {
					break
				}
			}
			ve++
		}
		if escOpen && ve < n && ve > vs && in[ve-1] == '\\' {
			ve--
		}
	} else {
		for ve < n && !isValueEnd(in[ve]) {
			ve++
		}
		if kind == kindFull {
			ve = s.extendScheme(vs, ve)
		}
	}
	if ve <= vs {
		return j
	}
	s.hits++
	s.out = append(s.out, in[j:vs]...)
	if kind == kindAccount {
		s.out = append(s.out, maskAccount(in[vs:ve])...)
	} else {
		s.out = append(s.out, redacted...)
	}
	return ve
}

// extendScheme: a value that is only an auth scheme word ("Bearer", "Basic") goes on to the credential.
func (s *scan) extendScheme(vs, ve int) int {
	in := s.in
	n := len(in)
	for equalFold(in[vs:ve], bearerWord) || equalFold(in[vs:ve], "basic") {
		p := ve
		for p < n && in[p] == ' ' {
			p++
		}
		if p == ve || p >= n {
			break
		}
		e := p
		for e < n && !isValueEnd(in[e]) {
			e++
		}
		if e == p {
			break
		}
		vs, ve = p, e
	}
	return ve
}

// maskAccount keeps the last 3 characters; a value of 3 or fewer is masked completely. The mask is
// a fixed three stars: it does not show the length.
func maskAccount(v []byte) []byte {
	if utf8.RuneCount(v) <= 3 {
		return []byte(redacted)
	}
	cut := len(v)
	for k := 0; k < 3; k++ {
		_, sz := utf8.DecodeLastRune(v[:cut])
		cut -= sz
	}
	return append([]byte("***"), v[cut:]...)
}
