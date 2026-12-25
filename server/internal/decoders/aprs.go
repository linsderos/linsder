package decoders

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/store"
)

var aprsRe = regexp.MustCompile(`([A-Z0-9]{1,6}(?:-\d{1,2})?)>([^:]+):(.*)$`)

// positions: !DDMM.mmN/DDDMM.mmE  or  =  ; /DDHHMMzDDMM.mmN/... or @
var aprsPosRe = regexp.MustCompile(`^[!=/@](?:\d{6}[zh/])?(\d{2})(\d{2}\.\d{2})([NS])[\\/0-9A-Za-z&>]{1}(\d{3})(\d{2}\.\d{2})([EW])`)

// ParseAPRS handles direwolf's monitor output (the "[0] CALL>PATH:payload" lines).
func ParseAPRS(line, mode string, freqMHz float64, at time.Time) (store.SignalEvent, bool) {
	line = strings.TrimSpace(line)
	m := aprsRe.FindStringSubmatch(line)
	if m == nil {
		return store.SignalEvent{}, false
	}
	payload := strings.TrimSpace(cleanText(m[3]))
	if payload == "" {
		return store.SignalEvent{}, false
	}
	ev := store.SignalEvent{
		Timestamp: at,
		Mode:      mode,
		FreqMHz:   freqMHz,
		Callsign:  m[1],
		Path:      strings.TrimSpace(cleanText(m[2])),
		Message:   payload,
	}
	if p := aprsPosRe.FindStringSubmatch(payload); p != nil {
		latD, _ := strconv.ParseFloat(p[1], 64)
		latM, _ := strconv.ParseFloat(p[2], 64)
		lonD, _ := strconv.ParseFloat(p[4], 64)
		lonM, _ := strconv.ParseFloat(p[5], 64)
		lat := latD + latM/60
		lon := lonD + lonM/60
		if p[3] == "S" {
			lat = -lat
		}
		if p[6] == "W" {
			lon = -lon
		}
		if lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			ev.Lat, ev.Lon = &lat, &lon
		}
	}
	return ev, true
}
