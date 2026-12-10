package transport

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/internal/logger"
)

var dispatchLog = logger.New("ssi_sdk.transport.dispatch")

// DecodeMessage decodes a raw frame into a map. It returns nil when the frame is not a JSON
// object. The frame content is never logged (it can carry account numbers); only its size is.
func DecodeMessage(raw []byte) map[string]interface{} {
	var message map[string]interface{}
	if err := json.Unmarshal(raw, &message); err != nil || message == nil {
		dispatchLog.Debug("Received a non-object message (%d bytes)", len(raw))
		return nil
	}
	return message
}

// IsAck reports whether a frame is a reply to a request (has method and status, no topic).
func IsAck(message map[string]interface{}) bool {
	_, hasMethod := message["method"]
	_, hasStatus := message["status"]
	_, hasTopic := message["topic"]
	return hasMethod && hasStatus && !hasTopic
}

// RoutesOf returns every route whose handlers should see this frame, most specific first:
//
//   - a frame with a channel goes to that channel's handlers (DATA/TRADING/HEARTBEAT), and an
//     ack among them also goes to the ack route;
//   - {"code","msg"} without a channel is the server rejecting the connection;
//   - a frame with an id answers a request sent on the trading socket;
//   - {"trading": "...", "data": "..."} is the reply to LIST_SUBSCRIPTION.
//
// Anything else yields no route and is dropped.
func RoutesOf(message map[string]interface{}) []string {
	var routes []string
	if channel, ok := message["channel"].(string); ok && channel != "" {
		routes = append(routes, channel)
		if IsAck(message) {
			routes = append(routes, ssi.WSRouteAck)
		}
		return routes
	}
	_, hasID := message["id"]
	_, hasCode := message["code"]
	_, hasMsg := message["msg"]
	_, hasMessage := message["message"]
	_, hasTopic := message["topic"]
	_, hasTrading := message["trading"]
	_, hasData := message["data"]
	switch {
	case hasID:
		routes = append(routes, ssi.WSRouteID)
	case hasCode && (hasMsg || hasMessage):
		routes = append(routes, ssi.WSRouteError)
	case !hasTopic && (hasTrading || hasData):
		routes = append(routes, ssi.WSRouteListSubscription)
	case IsAck(message):
		routes = append(routes, ssi.WSRouteAck)
	}
	return routes
}

func hasRoute(routes []string, route string) bool {
	for _, r := range routes {
		if r == route {
			return true
		}
	}
	return false
}

// ackRejectedLimit is the section the server adds when topics were cut by the per-connection
// subscription limit (100).
const ackRejectedLimit = "Rejected (subscription limit reached)"

// ackCategories are the refusal sections of a subscribe ack, in the order AckErrorCategory
// reports them. The limit section is last so error acks classify as they did before it existed.
var ackCategories = []string{"Denied (account)", "Denied (scope)", "Invalid", ackRejectedLimit}

// AckErrorCategory says why the server refused a request, from an {"status": "error"} ack:
// "Denied (account)", "Denied (scope)", "Invalid", "Rejected (subscription limit reached)" or
// "error". It returns "" when the frame is not an error ack. Only the category is returned: the
// server's text names the topics (and so possibly account numbers), which must not reach a log.
func AckErrorCategory(message map[string]interface{}) string {
	if !IsAck(message) || strings.ToLower(fmt.Sprint(message["status"])) != "error" {
		return ""
	}
	text := ""
	if v, ok := message["message"]; ok && v != nil {
		text = strings.ToLower(fmt.Sprint(v))
	}
	for _, category := range ackCategories {
		if strings.Contains(text, strings.ToLower(category)) {
			return category
		}
	}
	return "error"
}

// asciiLower lower-cases ASCII letters only, so byte offsets in the result are the same as in
// the input (strings.ToLower can change the length of some non-ASCII text).
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// ackPartialRejection summarises a subscribe/unsubscribe ack whose status is "ok" but whose
// message says part of it was refused (sections ". Invalid: ...", ". Denied (scope): ...",
// ". Denied (account): ...", ". Rejected (subscription limit reached): N topic(s)"). It returns
// "" when the frame is not an ok ack or nothing was refused. The summary has categories and
// counts only (for example "Invalid x2, Rejected (subscription limit reached) x1 (total 3)"):
// the server's text names the topics, and so possibly account numbers, and must not reach a log.
func ackPartialRejection(message map[string]interface{}) string {
	if !IsAck(message) || strings.ToLower(fmt.Sprint(message["status"])) != "ok" {
		return ""
	}
	raw, ok := message["message"].(string)
	if !ok || raw == "" {
		return ""
	}
	text := asciiLower(raw)

	type section struct {
		category string
		start    int // where ". <category>:" begins
		detail   int // where the detail text begins
	}
	var found []section
	for _, category := range ackCategories {
		marker := ". " + asciiLower(category) + ":"
		if at := strings.Index(text, marker); at >= 0 {
			found = append(found, section{category, at, at + len(marker)})
		}
	}
	if len(found) == 0 {
		return ""
	}
	sort.Slice(found, func(i, j int) bool { return found[i].start < found[j].start })

	parts := make([]string, 0, len(found))
	total := 0
	for i, s := range found {
		end := len(raw)
		if i+1 < len(found) {
			end = found[i+1].start
		}
		detail := strings.TrimSpace(raw[s.detail:end])
		count := 1
		if s.category == ackRejectedLimit {
			// "<n> topic(s)": read only the leading number.
			digits := 0
			for digits < len(detail) && digits < 9 && detail[digits] >= '0' && detail[digits] <= '9' {
				digits++
			}
			if n, err := strconv.Atoi(detail[:digits]); err == nil && n > 0 {
				count = n
			}
		} else {
			count = 0
			for _, item := range strings.Split(detail, ",") {
				if strings.TrimSpace(item) != "" {
					count++
				}
			}
			if count < 1 {
				count = 1
			}
		}
		total += count
		parts = append(parts, fmt.Sprintf("%s x%d", s.category, count))
	}
	return fmt.Sprintf("%s (total %d)", strings.Join(parts, ", "), total)
}

func topicsOf(value interface{}) ([]string, bool) {
	switch t := value.(type) {
	case []string:
		return t, true
	case []interface{}:
		out := make([]string, 0, len(t))
		for _, v := range t {
			s, ok := v.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

func withTopics(data map[string]interface{}, topics []string) map[string]interface{} {
	out := make(map[string]interface{}, len(data))
	for k, v := range data {
		out[k] = v
	}
	out["topics"] = topics
	return out
}

func encodedLen(data map[string]interface{}) int {
	b, err := json.Marshal(data)
	if err != nil {
		return 0
	}
	return len(b)
}

// SplitRequest splits a subscribe/unsubscribe request whose JSON would exceed maxBytes.
// FastConnect.Stream does not enforce a frame size limit in its code (the 4096 bytes there is only
// its read buffer size; it reassembles longer messages), but a gateway in front of it is not
// verified, so splitting at about 4000 bytes is kept as a defensive default: a request naming many
// topics is sent as several requests with the same method/channel and a share of the topics each.
// Anything else (no topics list, or small enough) is returned unchanged. A maxBytes <= 0 means
// ssi.WSMaxFrameBytes.
func SplitRequest(data map[string]interface{}, maxBytes int) []map[string]interface{} {
	if maxBytes <= 0 {
		maxBytes = ssi.WSMaxFrameBytes
	}
	topics, ok := topicsOf(data["topics"])
	if !ok || encodedLen(data) <= maxBytes {
		return []map[string]interface{}{data}
	}
	var parts []map[string]interface{}
	var current []string
	for _, topic := range topics {
		trial := withTopics(data, append(append([]string{}, current...), topic))
		if len(current) > 0 && encodedLen(trial) > maxBytes {
			parts = append(parts, withTopics(data, current))
			current = nil
		}
		current = append(current, topic)
	}
	if len(current) > 0 {
		parts = append(parts, withTopics(data, current))
	}
	return parts
}

// SplitSubscriptions parses a LIST_SUBSCRIPTION reply into {"trading": [...], "data": [...]}.
// The server joins topics with ";". A missing key or an empty string is an empty list.
func SplitSubscriptions(message map[string]interface{}) map[string][]string {
	result := map[string][]string{}
	for _, key := range []string{"trading", "data"} {
		text, _ := message[key].(string)
		list := []string{}
		for _, topic := range strings.Split(text, ";") {
			if topic != "" {
				list = append(list, topic)
			}
		}
		result[key] = list
	}
	return result
}
