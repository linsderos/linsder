package acars

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/store"
)

// All messages here are invented in the form of real ones.

var at = time.Date(2026, 12, 1, 14, 12, 0, 0, time.UTC)

func ev(sec int, label, number, text string, meta ...string) store.SignalEvent {
	e := store.SignalEvent{ID: number + text, Timestamp: at.Add(time.Duration(sec) * time.Second), Mode: "acars", Flight: "BA1234", Tail: "G-ABCD", Label: label, Message: text, Meta: map[string]string{"number": number}}
	if text == "" {
		e.Message = "(label " + label + ", no text)"
	}
	for i := 0; i+1 < len(meta); i += 2 {
		e.Meta[meta[i]] = meta[i+1]
	}
	return e
}

func one(t *testing.T, evs ...store.SignalEvent) Message {
	t.Helper()
	m := Read(evs)
	if len(m) != 1 {
		t.Fatalf("%d messages: %+v", len(m), m)
	}
	return m[0]
}

func has(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%q is missing in %q", w, got)
		}
	}
}

const plf = "PLF 1 01DEC26 1410 G-ABCD BAW1234 EGLL/EDDF BCG59-U000-08E7 BCG38-0MFC-0017 L 1207 01DEC26\n" +
	"FDE 34211500 A 1210 01DEC26\nMSG 3420113 A 1211 01DEC26 ER I 3 PL\nDB LEFT AHRU SENSOR\n" +
	"OC 1223 01DEC26 : 1223 01DEC26\nOC 1218 01DEC26 : 1219 01DEC26\nEOR"

func TestFaultReport(t *testing.T) {
	m := one(t, ev(0, "H1", "D12A", plf))
	if m.Kind != "fault" || m.Route != "London (EGLL) to Frankfurt am Main (EDDF)" || m.Airline != "British Airways" {
		t.Errorf("%+v", m)
	}
	has(t, m.Text, "2 faults")
	var all string
	for _, f := range m.Facts {
		all += f.Name + ": " + f.Value + "\n"
	}
	has(t, all, "Aircraft type: Boeing 737 MAX", "Report written: 14:10 UTC", "Fault 1: Navigation. Shown to the pilots, code 34211500, at 12:10 UTC",
		"Fault 2: Navigation. Maintenance message 3420113, LEFT AHRU SENSOR, seen 2 times between 12:18 and 12:23 UTC, each time for a minute or less")
	if strings.Contains(m.Note, "received") {
		t.Errorf("nothing is missing here: %q", m.Note)
	}
	m = one(t, ev(0, "H1", "D12A", "PLF 1 01DEC26 1406 G-ABCD BAW1234 EGLL/EDDF BCG59-U000-08E7 L 1211 01DEC26\nEOR"))
	has(t, m.Text, "No faults")
	m = one(t, ev(0, "H1", "D12A", "PLF 1 01DEC26 1406 G-ABCD BAW1234 EGLL/EDDF BCG59-U000-08E7 L 1211 01DEC26\nMSG 34", "more", "1"))
	has(t, m.Text, "The received parts name no fault")
	has(t, m.Note, noEnd)
}

func TestPartsAndPages(t *testing.T) {
	cut := []int{0, 50, 100, 150, 200, len(plf)}
	var parts []string
	for i := 1; i < len(cut); i++ {
		parts = append(parts, plf[cut[i-1]:cut[i]])
	}
	name := func(i int) string { return "D12" + string(rune('A'+i)) }
	var all []store.SignalEvent
	for i, p := range parts {
		more := []string{}
		if i < len(parts)-1 {
			more = []string{"more", "1"}
		}
		all = append(all, ev(4*i, "H1", name(i), p, more...))
	}
	m := one(t, append(all, all[1], all[3])...) // two parts were sent twice
	if m.Raw != plf || m.Parts != 5 || m.Repeats != 0 {
		t.Fatalf("parts %d, repeats %d, raw %q", m.Parts, m.Repeats, m.Raw)
	}
	whole := all[4]
	whole.Message, whole.Meta = plf, map[string]string{"number": name(4), "whole": "1"}
	if m = one(t, all[0], whole); m.Raw != plf || m.Parts != 5 {
		t.Fatalf("the decoder's own assembly was not used: %d %q", m.Parts, m.Raw)
	}
	m = one(t, all[0], all[1], all[4])
	has(t, m.Note, "Parts 3 and 4 of the message were not received.")
	has(t, m.Raw, "…")
	m = one(t, all[0], all[1], all[2], all[3])
	has(t, m.Note, noEnd)

	// Two pages, the start of the first one was missed. The times still belong to one report.
	p2 := "OC 1302 01DEC26 : 1302 01DEC26\nOC 1301 01DEC26 : 1301 01DEC26\nOC 1300 01DEC26 : 1300 01DEC26"
	p3 := "PLF 3 01DEC26 1410 G-ABCD BAW1234 EGLL/EDDF BCG59-U000-08E7 L 1207 01DEC26\nOC 1223 01DEC26 : - -\nEOR"
	m = one(t, ev(0, "H1", "D12C", p2), ev(30, "H1", "D13A", p3))
	has(t, m.Text, "seen 4 times between 12:23 and 13:02 UTC", "still there when the report was sent", "a part that was not received")
	has(t, m.Note, "Parts 1 and 2 of the message", "One earlier page was not received.")
	if len(Read([]store.SignalEvent{ev(0, "H1", "D12A", plf), ev(3600, "H1", "D13A", plf)})) != 2 {
		t.Error("two reports an hour apart are two messages")
	}
}

func TestWeatherAndPosition(t *testing.T) {
	for _, text := range []string{
		"ABS001DA_        EGLLEDDF117\n 50900   31001403 36992-51-229017X20NXW0130170000--",
		"ABS001DA_        EGLLEDDF117   50900   31001403 36992-51-229017X20NXW0130170000--", // stored by an older version
	} {
		m := one(t, ev(0, "H1", "F01A", text))
		if m.Kind != "weather" || m.Lat == nil || *m.Lat != 50.9 || *m.Lon != 3.1 || m.From != "EGLL" || m.To != "EDDF" {
			t.Errorf("%+v", m)
		}
		has(t, m.Text, "14:03 UTC", "36,992 ft", "Outside −51 °C", "wind from the south-west (229°) at 17 kt")
	}
	m := one(t, ev(0, "H1", "F01A", "ABS026AA_G-ABCD,B738,261201,BA1234,EGLL,EDDF,\nN5128.2,W00027.0,011403, 36992,-51.5,229,017,CR,,0,\n"))
	has(t, m.Text, "Outside −51.5 °C")
	if m.Lon == nil || math.Abs(*m.Lon+0.45) > 1e-6 {
		t.Errorf("%+v", m)
	}
	m = one(t, ev(0, "16", "M01A", "PC25ZE/01DEC26 14:10:12,21370,1450,  94,N 51.470 W  0.450"))
	if m.Kind != "position" || *m.Lat != 51.47 || *m.Lon != -0.45 {
		t.Errorf("%+v", m)
	}
	has(t, m.Text, "Over London at 14:10 UTC", "21,370 ft", "Expected to land at 14:50 UTC")
	m = one(t, ev(0, "23", "M01A", "/262512/1410/05AB/37984/N 51.470/W 0.450/236/"))
	has(t, m.Text, "14:10 UTC", "37,984 ft")
	m = one(t, ev(0, "H1", "F01A", "POSN51282W000270,OCK,141000,350,DVR,141800,KONAN,M54,26507145,,1234"))
	has(t, m.Text, "35,000 ft", "14:10 UTC")
	if len(m.Facts) != 4 || m.Facts[1].Value != "DVR, at 14:18 UTC" || m.Facts[2].Value != "−54 °C" {
		t.Errorf("%+v", m.Facts)
	}
	m = one(t, ev(0, "H1", "F01A", "FPN/RP:DA:EGLL:AA:EDDF:F:DVR.UL9.KONAN"))
	has(t, m.Text, "from London (EGLL) to Frankfurt am Main (EDDF)")
	m = one(t, ev(0, "5Z", "M01A", "METAR EGLL 011150Z 18008G20KT 9999 SCT040 M02/M04 Q1021="))
	has(t, m.Text, "London (EGLL) at 11:50 UTC", "wind from the south (180°) at 8 kt, gusts of 20 kt", "scattered clouds at 4,000 ft", "−2 °C", "pressure 1021 hPa")
}

func TestRequestsLinksAndText(t *testing.T) {
	has(t, one(t, ev(0, "B9", "L01A", "/EDDF.TI2/024EDDFDABC1")).Text, "departure information of Frankfurt am Main (EDDF)")
	has(t, one(t, ev(0, "5U", "M01A", "EGLL EDDF EHAM-FS")).Text, "London (EGLL), Frankfurt am Main (EDDF) and Amsterdam (EHAM)")
	has(t, one(t, ev(0, "SA", "S01A", "0EV091605VS/")).Text, "Link by VHF radio set up at 09:16 UTC. Available: VHF radio, satellite.")
	has(t, one(t, ev(0, "QB", "M01A", "", "wheels_off", "1218")).Text, "Took off at 12:18 UTC")
	for _, l := range []string{"Q0", "5V", "_d"} {
		if m := one(t, ev(0, l, "S01A", "")); m.Kind != "link" || m.Raw != "" {
			t.Errorf("%s: %+v", l, m)
		}
	}
	if m := one(t, ev(0, "5Z", "M01A", "DEPARTURE DELAY 15 MIN\nGATE B14")); m.Kind != "text" || m.Text != "DEPARTURE DELAY 15 MIN GATE B14" {
		t.Errorf("%+v", m)
	}
	if m := one(t, ev(0, "H2", "M01A", "47U(5(+D,,4NX39KOUEUY4Y8A,H,+(J9J088BDEDYK7KVQNVUU8NG:+:2+ME+MKMQ8OQJJPKVU+KWE+J")); m.Kind != "coded" {
		t.Errorf("%+v", m)
	}
	if m := one(t, ev(0, "80", "M01A", "3N01 1 0934/01 EGLL/EDDF .G-ABCD 99887")); m.Kind != "other" || m.From != "EGLL" {
		t.Errorf("%+v", m)
	}
}

func TestPlain(t *testing.T) {
	for want, e := range map[string]store.SignalEvent{
		"Fault report from the maintenance computer, part 1 of a long message": ev(0, "H1", "D12A", plf[:120], "more", "1"),
		"Link test":                        ev(0, "Q0", "S01A", ""),
		"Acknowledgement":                  ev(0, "_d", "S01A", ""),
		"GATE B14 CONFIRMED":               ev(0, "5Z", "M01A", "GATE B14\nCONFIRMED"),
		"Airline message: 3N01 0934 99887": ev(0, "80", "M01A", "3N01 0934\n99887"),
		"Took off. Took off at 12:18 UTC.": ev(0, "QB", "M01A", "", "wheels_off", "1218"),
		"Weather request. The crew asks for the weather at London (EGLL).":      ev(0, "5U", "M01A", "EGLL-FS"),
		"System report, part 2 of a long message":                               ev(0, "H1", "D12B", "220 01DEC26 : 1220"),
		"Fault report from the maintenance computer. No faults on this flight.": ev(0, "H1", "D12B", "PLF 1 01DEC26 1406 G-ABCD BAW1234 EGLL/EDDF L 1211 01DEC26\nEOR", "whole", "1"),
	} {
		if got := Plain(e); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestDecodedContent(t *testing.T) {
	c := `{"arinc622":{"msg_type":"cr1_apdu","crc_ok":true,"cpdlc":{"err":false,"atc_uplink_msg":{"header":{"msg_id":3,"timestamp":{"hour":14,"min":10,"sec":5}},"atc_uplink_msg_element_id":{"choice":"uM20Altitude","choice_label":"CLIMB TO [altitude]","data":{"alt":{"choice":"altitudeFlightLevel","data":{"flight_level":{"val":350,"unit":"FL"}}}}}}}}}`
	m := one(t, ev(0, "AA", "L01A", "/LONCAYA.AT1.G-ABCD214823", "decoded", c))
	if m.Kind != "control" || m.Title != "Message from the controller" || m.Text != "CLIMB TO 350 FL." {
		t.Errorf("%q %q", m.Title, m.Text)
	}
	a := `{"arinc622":{"adsc":{"tags":[{"basic_report":{"lat":51.47,"lon":-0.45,"alt":35000,"ts_sec":605.1}},{"meteo_data":{"wind_spd_kts":45.0,"wind_dir_true_deg":270.0,"wind_dir_valid":true,"temp_c":-54.5}}],"err":false}}}`
	m = one(t, ev(0, "B6", "L01A", "/LONCAYA.ADS.G-ABCD0725", "decoded", a))
	if m.Kind != "position" || m.Lat == nil || *m.Lat != 51.47 || len(m.Facts) != 2 || m.Facts[0].Value != "from the west (270°) at 45 kt" {
		t.Errorf("%+v", m)
	}
	for _, bad := range []string{"{", "[]", `{"a":`, "null", strings.Repeat(`{"a":`, 5000)} {
		one(t, ev(0, "AA", "L01A", "/X", "decoded", bad))
	}
}

func FuzzRead(f *testing.F) {
	for _, s := range []string{plf, "ABS001DA_        EGLLEDDF117\n 50900   31001403 36992-51-229017X", "POSN51282W000270,OCK,141000,350,DVR,141800,KONAN,M54,26507145", "METAR EGLL 011150Z VRB02KT CAVOK 12/M04 A2992",
		"FDE 3421150 A 1210 01XXX26\nOC 9999 99ZZZ99 : - -", "0EV256099Q/", "/262512/9999/05AB/37984/N 51.470/W 0.450/"} {
		f.Add("H1", "D12A", s)
		f.Add("16", "D12B", s)
	}
	f.Fuzz(func(t *testing.T, label, number, text string) {
		Read([]store.SignalEvent{ev(0, label, number, text), ev(9, label, "D12C", text)})
		Plain(ev(0, label, number, text))
	})
}
