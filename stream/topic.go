package stream

import (
	"fmt"
	"regexp"
	"strings"

	ssi "github.com/SSI-Securities-Inc/ssi-sdk-go/v3"
	"github.com/SSI-Securities-Inc/ssi-sdk-go/v3/market"
)

// topicTypes are the topic types the server implements. asset.* / margin.* are not live yet, so
// subscribing to them would only ever be silently ignored.
var topicTypes = map[string]bool{
	"trade": true, "quote": true, "room": true, "put": true, "oddlot": true, "market": true,
	"order": true, "portfolio": true, "trade.index": true, "indexsummary": true,
}

var streamIntervals = map[string]bool{"tick": true, "1m": true, "5m": true}

var topicAliases = map[string]string{"UPCOMINDEX": "HNXUPCOMINDEX"}

// StreamIntervalAll is the "@*" interval: the server only fans a basket index (VN30) or an
// exchange (HOSE) out to its symbols with it, so a bare "trade.VN30" never matches a tick.
const StreamIntervalAll = market.Timeframe("*")

var allIntervalTopicTypes = map[string]bool{
	"trade": true, "quote": true, "room": true, "put": true, "oddlot": true,
}

const (
	// maxSymbolsPerTopic is the most distinct codes one '-'-joined topic may name (the server's
	// TopicPattern.MaxSymbolsPerTopic).
	maxSymbolsPerTopic = 100
	// maxSymbolLength is the longest single code of a market-type topic (the server's
	// MaxSymbolLength). An order/portfolio account key has no length cap.
	maxSymbolLength = 64
)

var (
	// symbolRE is one symbol / index / exchange code: letters, digits and '_', 1..maxSymbolLength.
	symbolRE = regexp.MustCompile(`\A[A-Za-z0-9_]{1,64}\z`)
	// accountKeyRE is an order/portfolio account key: ONE token that may contain '-' but is never
	// split into a list. No length cap (the server has none, the SDK must not be stricter); only
	// the character set is checked, so no control character, space, '@' or ','.
	accountKeyRE = regexp.MustCompile(`\A[A-Za-z0-9_]+(?:-[A-Za-z0-9_]+)*\z`)
)

// validateFilter checks the filter the way the server's TopicPattern.ParseList would. Market-type
// filter: "*", one code, or a LIST of codes joined with '-' ("ACB-SSI-HPG" is the three symbols,
// NOT an alphabetical range): at most 100 distinct codes (case-insensitive; a repeat is dropped by
// the server and does not count), each 1..64 letters, digits or '_'. Order/portfolio filter: "*" or
// one account key, never split on '-'. Error messages never repeat the filter (an account key must
// not reach a log).
func validateFilter(topicType, filter string) error {
	if filter == "" {
		return ssi.NewValidationError("invalid topic filter: empty")
	}
	if filter == "*" {
		return nil
	}
	if topicType == "order" || topicType == "portfolio" {
		if !accountKeyRE.MatchString(filter) {
			return ssi.NewValidationError(fmt.Sprintf(
				"invalid %s topic filter: use '*' or one account key of letters, digits, '_' and '-'", topicType))
		}
		return nil
	}
	distinct := make(map[string]struct{})
	for _, item := range strings.Split(filter, "-") {
		if !symbolRE.MatchString(item) {
			return ssi.NewValidationError(fmt.Sprintf(
				"invalid topic filter: each symbol must be 1..%d letters, digits or '_' (a '-' separates symbols in a list)",
				maxSymbolLength))
		}
		distinct[strings.ToUpper(item)] = struct{}{}
	}
	if len(distinct) > maxSymbolsPerTopic {
		return ssi.NewValidationError(fmt.Sprintf(
			"a topic may name at most %d distinct symbols, got %d", maxSymbolsPerTopic, len(distinct)))
	}
	return nil
}

func intervalText(interval market.Timeframe) string {
	text := string(interval)
	if strings.EqualFold(text, "tick") {
		return "tick"
	}
	return text
}

// BuildTopic builds one topic string, e.g. "trade.VNM@1m" or "trade.index.VN30".
//
// filter is "*", a code ("VNM", "HOSE") or a LIST of codes joined with '-' ("ACB-SSI-HPG" is the
// three symbols ACB, SSI and HPG; it is not an alphabetical range): up to 100 distinct codes, each
// 1..64 letters, digits or '_', and every code counts once toward the server's 100-subscription
// cap per connection. A comma list is rejected (pass a slice to BuildTopics for one topic per
// code). For order / portfolio the filter is "*" or ONE account key (letters, digits, '_' and '-',
// no length cap) and is never split. Codes are upper-cased except for order / portfolio accounts,
// and UPCOMINDEX is rewritten to HNXUPCOMINDEX. A bare "trade.VN30" is only an exact key: use
// "@tick" for a symbol and "@*" for a basket or exchange. interval ("tick", "1m", "5m" or empty
// for none) is only valid for trade and trade.index; a trade.index candle needs concrete codes,
// not "*". StreamIntervalAll ("*") is the basket/exchange fan-out ("trade.VN30@*",
// "quote.HOSE@*"): valid for trade, quote, room, put and oddlot with ONE concrete index or
// exchange code, never with a list.
func BuildTopic(topicType, filter string, interval market.Timeframe) (string, error) {
	if !topicTypes[topicType] {
		return "", ssi.NewValidationError(fmt.Sprintf("unknown topic type '%s'", topicType))
	}
	if err := validateFilter(topicType, filter); err != nil {
		return "", err
	}
	if topicType != "order" && topicType != "portfolio" {
		filter = strings.ToUpper(filter)
	}
	if alias, ok := topicAliases[filter]; ok {
		filter = alias
	}

	topic := topicType + "." + filter
	if interval == "" {
		return topic, nil
	}
	text := intervalText(interval)
	if text == string(StreamIntervalAll) {
		if !allIntervalTopicTypes[topicType] {
			return "", ssi.NewValidationError(fmt.Sprintf("interval '*' is not valid for %s", topicType))
		}
		if strings.Contains(filter, "-") {
			return "", ssi.NewValidationError("interval '*' cannot be used with a symbol list; give one index or exchange code")
		}
		if !symbolRE.MatchString(filter) {
			return "", ssi.NewValidationError("interval '*' needs one concrete index or exchange code")
		}
		return topic + "@" + text, nil
	}
	if topicType != "trade" && topicType != "trade.index" {
		return "", ssi.NewValidationError(
			fmt.Sprintf("interval is only valid for trade and trade.index, not %s", topicType))
	}
	if !streamIntervals[text] {
		return "", ssi.NewValidationError(
			fmt.Sprintf("interval must be one of 1m, 5m, tick, got '%s'", text))
	}
	// A list of concrete indices is fine (each code is one index's own candle); only "*" is refused.
	if topicType == "trade.index" && filter == "*" {
		return "", ssi.NewValidationError("trade.index intervals need one concrete index, not a wildcard")
	}
	return topic + "@" + text, nil
}

// BuildTopics builds one topic per filter; an empty list is an error.
func BuildTopics(topicType string, filters []string, interval market.Timeframe) ([]string, error) {
	if len(filters) == 0 {
		return nil, ssi.NewValidationError("at least one symbol is required")
	}
	topics := make([]string, 0, len(filters))
	for _, f := range filters {
		t, err := BuildTopic(topicType, f, interval)
		if err != nil {
			return nil, err
		}
		topics = append(topics, t)
	}
	return topics, nil
}
