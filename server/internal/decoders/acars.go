package decoders

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/store"
)

type acarsJSON struct {
	Timestamp float64         `json:"timestamp"`
	Freq      float64         `json:"freq"`
	Level     float64         `json:"level"`
	Flight    string          `json:"flight"`
	Tail      string          `json:"tail"`
	Label     string          `json:"label"`
	Text      string          `json:"text"`
	Mode      string          `json:"mode"`
	Channel   int             `json:"channel"`
	Error     int             `json:"error"`
	BlockID   any             `json:"block_id"`
	Ack       any             `json:"ack"`
	MsgNo     string          `json:"msgno"`
	End       bool            `json:"end"`
	Depa      string          `json:"depa"`
	Dsta      string          `json:"dsta"`
	ETA       string          `json:"eta"`
	GateOut   string          `json:"gtout"`
	GateIn    string          `json:"gtin"`
	WheelsOff string          `json:"wloff"`
	WheelsOn  string          `json:"wlin"`
	Sublabel  string          `json:"sublabel"`
	MFI       string          `json:"mfi"`
	Libacars  json.RawMessage `json:"libacars"`
}

// Positions in ACARS text are written in several house styles. Each one here is
// strict enough not to mistake other numbers for a place.
var (
	acarsMinRe = regexp.MustCompile(`([NS])\s?(\d{2})(\d{2})[.]?(\d)[ ,/]?([EW])\s?(\d{3})(\d{2})[.]?(\d)(?:\D|$)`) // N41012E028570, N4101.2E02857.0
	acarsDecRe = regexp.MustCompile(`([NS])\s?(\d{2}\.\d{2,4})[ ,/]{0,2}([EW])\s?(\d{2,3}\.\d{2,4})(?:\D|$)`)       // N41.0123,E028.9512
)

// acarsPosition finds a position report in the text.
func acarsPosition(text string) (lat, lon float64, ok bool) {
	num := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
	if m := acarsMinRe.FindStringSubmatch(text); m != nil {
		mi, mo := num(m[3]+"."+m[4]), num(m[7]+"."+m[8])
		if mi < 60 && mo < 60 {
			lat, lon, ok = num(m[2])+mi/60, num(m[6])+mo/60, true
			if m[1] == "S" {
				lat = -lat
			}
			if m[5] == "W" {
				lon = -lon
			}
		}
	} else if m := acarsDecRe.FindStringSubmatch(text); m != nil {
		lat, lon, ok = num(m[2]), num(m[4]), true
		if m[1] == "S" {
			lat = -lat
		}
		if m[3] == "W" {
			lon = -lon
		}
	}
	if !ok || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return 0, 0, false
	}
	return lat, lon, true
}

// ParseACARS handles JSON lines from `acarsdec -o 4`.
func ParseACARS(line string, fallback time.Time) (store.SignalEvent, bool) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") {
		return store.SignalEvent{}, false
	}
	var a acarsJSON
	if err := json.Unmarshal([]byte(line), &a); err != nil {
		return store.SignalEvent{}, false
	}
	at := fallback
	if a.Timestamp > 1e9 {
		sec := math.Floor(a.Timestamp)
		at = time.Unix(int64(sec), int64((a.Timestamp-sec)*1e9)).UTC()
	}
	text := strings.TrimSpace(cleanText(a.Text))
	if text == "" && a.Label == "" && a.Flight == "" {
		return store.SignalEvent{}, false
	}
	ev := store.SignalEvent{
		Timestamp: at,
		Mode:      "acars",
		FreqMHz:   a.Freq,
		Callsign:  strings.TrimLeft(strings.TrimSpace(cleanText(a.Tail)), "."),
		Flight:    strings.TrimSpace(cleanText(a.Flight)),
		Tail:      strings.TrimLeft(strings.TrimSpace(cleanText(a.Tail)), "."),
		Label:     strings.TrimSpace(cleanText(a.Label)),
		Message:   text,
	}
	if ev.Message == "" {
		ev.Message = "(label " + ev.Label + ", no text)"
	}
	if a.Level != 0 {
		l := a.Level
		ev.SNR = &l
	}
	meta := map[string]string{}
	put := func(k, v string) {
		if v = strings.TrimSpace(cleanText(v)); v != "" && len(v) <= 40 {
			meta[k] = v
		}
	}
	put("from", a.Depa)
	put("to", a.Dsta)
	put("eta", a.ETA)
	put("gate_out", a.GateOut)
	put("gate_in", a.GateIn)
	put("wheels_off", a.WheelsOff)
	put("wheels_on", a.WheelsOn)
	put("number", a.MsgNo)
	put("sublabel", a.Sublabel)
	if a.Error > 0 {
		meta["errors"] = strconv.Itoa(a.Error)
	}
	if len(a.Libacars) > 2 && len(a.Libacars) < 6000 {
		meta["decoded"] = strings.TrimSpace(cleanText(string(a.Libacars)))
	}
	if len(meta) > 0 {
		ev.Meta = meta
	}
	if lat, lon, ok := acarsPosition(text); ok {
		ev.Lat, ev.Lon = &lat, &lon
	}
	return ev, true
}

type adsbFile struct {
	Aircraft []struct {
		Hex      string          `json:"hex"`
		Flight   string          `json:"flight"`
		AltBaro  json.RawMessage `json:"alt_baro"`
		GS       float64         `json:"gs"`
		Track    float64         `json:"track"`
		Lat      *float64        `json:"lat"`
		Lon      *float64        `json:"lon"`
		Squawk   string          `json:"squawk"`
		RSSI     float64         `json:"rssi"`
		Messages int             `json:"messages"`
		Seen     float64         `json:"seen"`
		BaroRate *float64        `json:"baro_rate"`
		GeomRate *float64        `json:"geom_rate"`
		Category string          `json:"category"`
		NavAlt   float64         `json:"nav_altitude_mcp"`
		Mach     float64         `json:"mach"`
		WS       float64         `json:"ws"`
		WD       float64         `json:"wd"`
		OAT      *float64        `json:"oat"`
		Type     string          `json:"type"`
	} `json:"aircraft"`
}

// ParseADSB converts readsb's aircraft.json into aircraft tracks.
func ParseADSB(raw []byte, stationLat, stationLon float64, now time.Time) ([]store.Aircraft, error) {
	var f adsbFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	out := make([]store.Aircraft, 0, len(f.Aircraft))
	for _, a := range f.Aircraft {
		if a.Hex == "" {
			continue
		}
		ac := store.Aircraft{
			Hex:      strings.ToLower(a.Hex),
			Flight:   strings.TrimSpace(cleanText(a.Flight)),
			SpeedKt:  a.GS,
			TrackDeg: a.Track,
			Lat:      a.Lat,
			Lon:      a.Lon,
			Squawk:   a.Squawk,
			RSSI:     a.RSSI,
			Messages: a.Messages,
			SeenAt:   now.Add(-time.Duration(a.Seen * float64(time.Second))),
		}
		if len(a.AltBaro) > 0 {
			s := strings.Trim(string(a.AltBaro), `"`)
			if v, err := strconv.Atoi(s); err == nil {
				ac.AltFt = v
			}
			ac.OnGround = s == "ground"
		}
		if r := a.BaroRate; r != nil {
			ac.ClimbFpm = int(*r)
		} else if r := a.GeomRate; r != nil {
			ac.ClimbFpm = int(*r)
		}
		if len(a.Category) == 2 {
			ac.Category = cleanText(a.Category)
		}
		ac.NavAltFt, ac.Mach, ac.WindKt, ac.WindDir, ac.OATC = int(a.NavAlt), a.Mach, a.WS, a.WD, a.OAT
		if len(a.Type) <= 16 {
			ac.Via = cleanText(a.Type)
		}
		switch a.Squawk {
		case "7500", "7600", "7700":
			ac.Emergency = true
		}
		if a.Lat != nil && a.Lon != nil && (stationLat != 0 || stationLon != 0) {
			ac.DistKm, ac.Bearing = DistBearing(stationLat, stationLon, *a.Lat, *a.Lon)
		}
		out = append(out, ac)
	}
	return out, nil
}

// DistBearing returns great-circle distance in km and initial bearing in degrees.
func DistBearing(lat1, lon1, lat2, lon2 float64) (float64, float64) {
	const R = 6371.0
	rad := math.Pi / 180
	p1, p2 := lat1*rad, lat2*rad
	dp := (lat2 - lat1) * rad
	dl := (lon2 - lon1) * rad
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	d := 2 * R * math.Asin(math.Min(1, math.Sqrt(a)))
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	b := math.Atan2(y, x) / rad
	return d, math.Mod(b+360, 360)
}
