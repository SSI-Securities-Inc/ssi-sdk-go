package tradingws

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The ack the trading WebSocket sends for a SUBSCRIBE is a frame {"method","channel","status",
// "message"} with no "id". This file turns it into a SubscribeAckResult.
//
// Everything here works on the TEXT of "message": the server gives no structured field for the
// topics it refused, so the parse is best effort and may stop matching if the wording changes.
//
// The server writes the names of the refused topics (they carry an account number) into "message"
// for Invalid, Denied (scope) and Denied (account), and only a count for Rejected (subscription
// limit reached). FAIL CLOSED: the server text is NEVER handed to the caller. The Message of a
// result is a summary the SDK builds from the parts it recognised (fixed wording plus numbers);
// any text it does not recognise is dropped and flagged with Unparsed. So a change of the server
// wording can make the result poorer, never leak a topic name.

// AckCountUnknown is the value of SubscribeAckResult.Subscribed or RejectedCategory.Count when the
// number could not be read from the server text.
const AckCountUnknown = -1

// Categories of refused topics the server writes after the summary of an ack.
const (
	RejectInvalid       = "Invalid"
	RejectDeniedScope   = "Denied (scope)"
	RejectDeniedAccount = "Denied (account)"
	RejectLimitReached  = "Rejected (subscription limit reached)"
)

// subscribeErrorCode is the ErrorCode of the *ssi.TradingWSError returned when the ack says the
// subscribe failed (kept here: errors.go is not part of this change).
const subscribeErrorCode = "SUBSCRIBE_ERROR"

const (
	// maxAckMessageChars is the longest Message (UTF-16 units) kept in a result or an error.
	maxAckMessageChars = 200
	maxAckNameChars    = 64
	maxAckStatusChars  = 32
	// maxAckCategories bounds Rejected: the server writes four categories at most.
	maxAckCategories = 8

	statusOK      = "ok"
	statusError   = "error"
	statusUnknown = "unknown"

	unknownStatusText = "subscribe ack had an unrecognised status"
	refusedText       = "subscribe refused by the server"
)

// RejectedCategory is one category of refused topics found in the ack text.
type RejectedCategory struct {
	// Category is one of RejectInvalid, RejectDeniedScope, RejectDeniedAccount, RejectLimitReached.
	Category string
	// Count is how many topics fell in this category: the number the server gave for
	// RejectLimitReached, or the number of names it listed (counted, never kept) for the others.
	// AckCountUnknown when it could not be read. A topic name that contains a comma makes the count
	// of the listed-name categories too high; that never exposes the name.
	Count int
}

// SubscribeAckResult is the typed result of a subscribe that waited for its ack. It holds no topic
// name and no free text of the server (see the note at the top of ack.go).
type SubscribeAckResult struct {
	// Method is the method the client sent (SUBSCRIBE), as the server echoed it (cleaned, cut).
	Method string
	// Channel is the channel the client sent, as the server echoed it (cleaned, cut).
	Channel string
	// Status is "ok" or "error" (the server's two words, matched after trim and ignoring ASCII
	// case, returned in lower case), else "unknown" (a fixed word, never the server text) with
	// Unparsed set. SubscribeWithAck returns an error for "error" and "unknown", so the result it
	// returns has Status "ok".
	Status string
	// Message is a summary BUILT BY THE SDK from the parts of the server text it recognised, for
	// example "Subscribed to 2 topic(s). Denied (account): 1 topic(s)"; empty when nothing was
	// recognised. It is never the server text itself and holds no topic name. Do not branch on it:
	// use Subscribed, Rejected and Partial.
	Message string
	// Subscribed is N of "Subscribed to N topic(s)" (it also counts duplicate topics);
	// AckCountUnknown when not found.
	Subscribed int
	// Rejected lists the refusal categories found in the text (text based); nil when none.
	Rejected []RejectedCategory
	// Partial is true when Status is "ok" but at least one topic was refused: the subscribe only
	// partly worked.
	Partial bool
	// Unparsed is true only when part of the server text was NOT recognised and was dropped (the
	// wording changed, "message" is not a string, or "status" is not ok/error). The dropped text
	// may have held topic names, so it is not exposed; treat the result as incomplete and check the
	// subscription by other means.
	Unparsed bool
}

// `. Category: ` markers the server inserts. Go's regexp is RE2 (linear time, no backtracking).
var ackMarker = regexp.MustCompile(`\.[\s\p{Zs}]*(Invalid|Denied \(scope\)|Denied \(account\)|Rejected \(subscription limit reached\)):[\s\p{Zs}]*`)

var (
	subscribedHead = regexp.MustCompile(`^Subscribed to (\d{1,9}) topic\(s\)\.?`)
	rejectedCount  = regexp.MustCompile(`^(\d{1,9})\s+topic\(s\)\.?`)
)

// Heads the server writes before the categories. Only these exact texts, or "Subscribed to N
// topic(s)", are rebuilt into the message; nothing else is.
var knownHeads = []string{"No valid topics to subscribe", "Only TRADING channel is supported", "Unknown method"}

// unsafeRune reports control, format (bidi overrides, zero-width), line/paragraph separator
// characters and the replacement character (what invalid UTF-8 and lone surrogates become).
func unsafeRune(r rune) bool {
	return r == utf8.RuneError || unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) ||
		unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// stripUnsafe removes the characters unsafeRune reports.
func stripUnsafe(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if !unsafeRune(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cleanAckText removes unsafe characters, trims, and cuts to max UTF-16 units on a character edge.
func cleanAckText(s string, max int) string {
	var b strings.Builder
	units := 0
	for _, r := range strings.TrimSpace(stripUnsafe(s)) {
		n := 1 // UTF-16 units
		if r >= 0x10000 {
			n = 2
		}
		if units+n > max {
			break
		}
		b.WriteRune(r)
		units += n
	}
	return strings.TrimRightFunc(b.String(), unicode.IsSpace)
}

type parsedMessage struct {
	head     string
	rejected []RejectedCategory
	// stray is true for text after Rejected that is not just "N topic(s)", or too many markers:
	// unknown text, dropped.
	stray bool
}

func parseAckMessage(text string) parsedMessage {
	matches := ackMarker.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return parsedMessage{head: text}
	}
	out := parsedMessage{head: text[:matches[0][0]]}
	for i, m := range matches {
		if len(out.rejected) >= maxAckCategories {
			out.stray = true
			break
		}
		category := text[m[2]:m[3]]
		end := len(text)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		body := strings.TrimSpace(text[m[1]:end])
		count := AckCountUnknown
		if category == RejectLimitReached {
			found := rejectedCount.FindStringSubmatchIndex(body)
			if found == nil {
				out.stray = true
			} else {
				if n, err := strconv.Atoi(body[found[2]:found[3]]); err == nil {
					count = n
				}
				// anything but "N topic(s)" is unknown text: dropped and flagged
				if strings.TrimSpace(body[found[1]:]) != "" {
					out.stray = true
				}
			}
		} else if body != "" {
			count = 0
			for _, name := range strings.Split(body, ",") {
				if strings.TrimSpace(name) != "" {
					count++
				}
			}
		}
		out.rejected = append(out.rejected, RejectedCategory{Category: category, Count: count})
	}
	return out
}

type readHeadResult struct {
	text       string // SDK-built text for the head ("" if unrecognised)
	subscribed int
	unparsed   bool // some of the head was not recognised and was dropped
}

func readAckHead(head string) readHeadResult {
	trimmed := strings.TrimSpace(head)
	if trimmed == "" {
		return readHeadResult{subscribed: AckCountUnknown}
	}
	if m := subscribedHead.FindStringSubmatchIndex(trimmed); m != nil {
		n, err := strconv.Atoi(trimmed[m[2]:m[3]])
		if err != nil {
			return readHeadResult{subscribed: AckCountUnknown, unparsed: true}
		}
		return readHeadResult{
			text:       "Subscribed to " + strconv.Itoa(n) + " topic(s)",
			subscribed: n,
			unparsed:   strings.TrimSpace(trimmed[m[1]:]) != "",
		}
	}
	for _, known := range knownHeads {
		if trimmed == known || trimmed == known+"." {
			return readHeadResult{text: known, subscribed: AckCountUnknown}
		}
	}
	return readHeadResult{subscribed: AckCountUnknown, unparsed: true}
}

// asciiLower lower-cases ASCII letters only (no Unicode folding such as the Kelvin sign).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// asciiEqualFold compares ignoring ASCII case only (like the server, and unlike strings.EqualFold,
// which would also match U+017F with "s").
func asciiEqualFold(a, b string) bool { return asciiLower(a) == asciiLower(b) }

// readAckStatus is the FAIL CLOSED allowlist for status: the server's two words "ok" / "error",
// after trim and ignoring ASCII case, in lower case. Anything else (missing, not a string, empty,
// too long, control character, an unknown word such as "denied") is "unknown", never echoed.
func readAckStatus(v interface{}) string {
	s, ok := v.(string)
	if !ok || len(s) > maxAckStatusChars {
		return statusUnknown
	}
	switch lower := asciiLower(strings.TrimSpace(s)); lower {
	case statusOK, statusError:
		return lower
	}
	return statusUnknown
}

func describeRejection(r RejectedCategory) string {
	if r.Count == AckCountUnknown {
		return r.Category
	}
	return r.Category + ": " + strconv.Itoa(r.Count) + " topic(s)"
}

// ackFromFrame builds the result from an ack frame. It never panics. FAIL CLOSED: Message is built
// here from recognised parts only (fixed wording and numbers); no server text and no topic name is
// copied into it. The caller decides what Status "error" means.
func ackFromFrame(frame map[string]interface{}) *SubscribeAckResult {
	rawMessage := frame["message"]
	text, isText := rawMessage.(string)
	// a message that is neither text nor empty cannot be read: dropped and flagged
	odd := !isText && rawMessage != nil
	parsed := parseAckMessage(stripUnsafe(text))
	head := readAckHead(parsed.head)
	parts := make([]string, 0, 1+len(parsed.rejected))
	if head.text != "" {
		parts = append(parts, head.text)
	}
	for _, r := range parsed.rejected {
		parts = append(parts, describeRejection(r))
	}
	status := readAckStatus(frame["status"])
	method, _ := frame["method"].(string)
	channel, _ := frame["channel"].(string)
	return &SubscribeAckResult{
		Method:     cleanAckText(method, maxAckNameChars),
		Channel:    cleanAckText(channel, maxAckNameChars),
		Status:     status,
		Message:    cleanAckText(strings.Join(parts, ". "), maxAckMessageChars),
		Subscribed: head.subscribed,
		Rejected:   parsed.rejected,
		Partial:    status == statusOK && len(parsed.rejected) > 0,
		// a status off the allowlist is text that was dropped: flagged like any other unknown text
		Unparsed: odd || parsed.stray || head.unparsed || status == statusUnknown,
	}
}
