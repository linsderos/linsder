package decoders

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/store"
)

// decode_ft8 prints lines such as:
//
//	000000 +16.5 +1.36 1000 ~  CQ G4ABC IO91
var ft8Line = regexp.MustCompile(`^\s*(\d{6})\s+([+-]?\d+(?:\.\d+)?)\s+([+-]?\d+(?:\.\d+)?)\s+(\d+)\s+~\s+(.+?)\s*$`)

var (
	callRe = regexp.MustCompile(`^[A-Z0-9]{1,3}[0-9][A-Z0-9]{0,3}[A-Z](/[A-Z0-9]{1,4})?$`)
	gridRe = regexp.MustCompile(`^[A-R]{2}[0-9]{2}$`)
)

func IsCallsign(s string) bool {
	s = strings.Trim(s, "<>")
	return len(s) >= 3 && len(s) <= 12 && callRe.MatchString(s)
}

func cleanText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, s)
}

// ParseFT8 turns one decode_ft8 output line into a signal event.
func ParseFT8(line string, dialMHz float64, at time.Time) (store.SignalEvent, bool) {
	m := ft8Line.FindStringSubmatch(line)
	if m == nil {
		return store.SignalEvent{}, false
	}
	snr, _ := strconv.ParseFloat(m[2], 64)
	hz, _ := strconv.ParseFloat(m[4], 64)
	text := strings.TrimSpace(cleanText(m[5]))
	if text == "" {
		return store.SignalEvent{}, false
	}
	ev := store.SignalEvent{
		Timestamp: at,
		Mode:      "ft8",
		FreqMHz:   math.Round((dialMHz+hz/1e6)*1e6) / 1e6,
		Message:   text,
		SNR:       &snr,
	}
	words := strings.Fields(strings.ToUpper(text))
	switch {
	case len(words) >= 2 && words[0] == "CQ":
		// CQ [DX|POTA|NA..] CALL GRID
		for _, w := range words[1:] {
			if IsCallsign(w) {
				ev.Callsign = strings.Trim(w, "<>")
				break
			}
		}
	case len(words) >= 2:
		if IsCallsign(words[1]) {
			ev.Callsign = strings.Trim(words[1], "<>")
		}
		if IsCallsign(words[0]) {
			ev.Target = strings.Trim(words[0], "<>")
		}
	}
	for _, w := range words {
		if w != "RR73" && gridRe.MatchString(w) {
			ev.Grid = w
			break
		}
	}
	return ev, true
}

// ParseJS8 parses `<snr> <dt> <hz> <text>` lines from js8decode.
func ParseJS8(line string, dialMHz float64, at time.Time) (store.SignalEvent, bool) {
	f := strings.Fields(line)
	if len(f) < 4 {
		return store.SignalEvent{}, false
	}
	snr, err1 := strconv.ParseFloat(f[0], 64)
	_, err2 := strconv.ParseFloat(f[1], 64)
	hz, err3 := strconv.ParseFloat(f[2], 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return store.SignalEvent{}, false
	}
	text := strings.TrimSpace(cleanText(strings.Join(f[3:], " ")))
	if text == "" {
		return store.SignalEvent{}, false
	}
	ev := store.SignalEvent{
		Timestamp: at,
		Mode:      "js8",
		FreqMHz:   math.Round((dialMHz+hz/1e6)*1e6) / 1e6,
		Message:   text,
		SNR:       &snr,
	}
	// JS8 frames look like "CALL: @ALLCALL message" or "CALL: TARGET message"
	if i := strings.Index(text, ":"); i > 0 && i <= 14 {
		cs := strings.ToUpper(strings.TrimSpace(text[:i]))
		if IsCallsign(cs) {
			ev.Callsign = cs
			rest := strings.Fields(strings.TrimSpace(text[i+1:]))
			if len(rest) > 0 && (strings.HasPrefix(rest[0], "@") || IsCallsign(strings.ToUpper(rest[0]))) {
				ev.Target = strings.ToUpper(rest[0])
			}
		}
	}
	for _, w := range strings.Fields(strings.ToUpper(text)) {
		if w != "RR73" && gridRe.MatchString(w) {
			ev.Grid = w
			break
		}
	}
	return ev, true
}
