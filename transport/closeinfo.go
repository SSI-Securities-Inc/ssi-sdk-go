package transport

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

const (
	// CloseMaxReasonRunes is the most characters CloseInfo.Reason keeps.
	CloseMaxReasonRunes = 120
	// CloseMaxReasonBytes is the most UTF-8 bytes CloseInfo.Reason keeps (a close frame carries at
	// most 123 bytes of reason text).
	CloseMaxReasonBytes = 123
	// CloseAbnormalClosure (1006) is reported when the socket drops without a close frame.
	CloseAbnormalClosure = websocket.CloseAbnormalClosure
)

// CloseInfo is what the server said when it ended a WebSocket: the close code and a short reason.
//
// Reason is text from the server. It is for people and logs only: do not branch on its content (the
// server's wording is not a contract). It is cleaned before you see it (control and invisible
// format characters removed, at most 120 characters / 123 bytes) and is never "invalid".
//
// Code is the close code (1000 normal, 1001 going away, 1008 policy violation, 1011 server error,
// ...). A socket that drops without a close frame is reported as 1006 with an empty Reason; a close
// frame without a status is 1005.
type CloseInfo struct {
	Code   int
	Reason string
}

// NewCloseInfo builds a CloseInfo from a raw code and the server's reason text (cleaned and cut).
func NewCloseInfo(code int, reason string) CloseInfo {
	return CloseInfo{Code: code, Reason: cleanCloseReason(reason)}
}

// IsNormal reports a normal close: 1000 (normal) or 1001 (going away).
func (c CloseInfo) IsNormal() bool {
	return c.Code == websocket.CloseNormalClosure || c.Code == websocket.CloseGoingAway
}

// String is `code 1008, reason "Token revoked"`, or only `code 1011` when the reason is empty.
func (c CloseInfo) String() string {
	if c.Reason == "" {
		return "code " + strconv.Itoa(c.Code)
	}
	return fmt.Sprintf("code %d, reason %q", c.Code, c.Reason)
}

// CloseInfoFromError reads the close code and reason out of the error a failed ReadMessage
// returned (a *websocket.CloseError). Any other error (the connection dropped without a close
// frame, a network error) is code 1006 with no reason. It never returns an error.
func CloseInfoFromError(err error) CloseInfo {
	var ce *websocket.CloseError
	if errors.As(err, &ce) && ce != nil {
		if ce.Code == websocket.CloseAbnormalClosure {
			// the library fills Text with its own "unexpected EOF": not from the server
			return CloseInfo{Code: CloseAbnormalClosure}
		}
		return NewCloseInfo(ce.Code, ce.Text)
	}
	return CloseInfo{Code: CloseAbnormalClosure}
}

// cleanCloseReason drops invalid UTF-8, control characters (including CR, LF, U+0085), invisible
// format characters (bidi overrides, zero-width) and line/paragraph separators (U+2028/2029), trims
// the result and cuts it to CloseMaxReasonRunes characters and CloseMaxReasonBytes bytes without
// splitting a character. The reason comes from the network, so it is treated as untrusted.
func cleanCloseReason(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		s = s[size:]
		if r == utf8.RuneError && size <= 1 {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == ' ' || r == ' ' {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	runes, bytes := 0, 0
	for i, r := range out {
		n := utf8.RuneLen(r)
		if runes+1 > CloseMaxReasonRunes || bytes+n > CloseMaxReasonBytes {
			return out[:i]
		}
		runes++
		bytes += n
	}
	return out
}
