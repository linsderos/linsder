package decoders

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/acars"
)

var now = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func TestParseFT8(t *testing.T) {
	// real decode_ft8 output (ft8_lib 9fec6ca)
	ev, ok := ParseFT8("000000 +16.5 +1.36 1000 ~  CQ G4ABC IO91", 14.074, now)
	if !ok {
		t.Fatal("expected a match")
	}
	if ev.Callsign != "G4ABC" || ev.Grid != "IO91" || ev.Mode != "ft8" {
		t.Fatalf("bad event: %+v", ev)
	}
	if math.Abs(ev.FreqMHz-14.075) > 1e-6 {
		t.Fatalf("freq %v", ev.FreqMHz)
	}
	if ev.SNR == nil || *ev.SNR != 16.5 {
		t.Fatalf("snr %v", ev.SNR)
	}

	ev, ok = ParseFT8("000000 -12.0 +0.30 1500 ~  G4ABC 9A2XYZ -12", 7.074, now)
	if !ok || ev.Callsign != "9A2XYZ" || ev.Target != "G4ABC" {
		t.Fatalf("directed: %+v ok=%v", ev, ok)
	}

	ev, ok = ParseFT8("000000 -20.0 +0.30 1500 ~  CQ POTA W1AW FN31", 14.074, now)
	if !ok || ev.Callsign != "W1AW" {
		t.Fatalf("cq pota: %+v", ev)
	}
	ev, ok = ParseFT8("000000 -02.0 +0.10 1200 ~  G4ABC 9A2XYZ RR73", 14.074, now)
	if !ok || ev.Grid != "" {
		t.Fatalf("RR73 must not parse as grid: %+v", ev)
	}

	for _, junk := range []string{"", "Decoded 1 messages, callsign hashtable size 1", "Max magnitude: -6.0 dB", "####"} {
		if _, ok := ParseFT8(junk, 14.074, now); ok {
			t.Fatalf("should not match %q", junk)
		}
	}
}

func TestParseJS8(t *testing.T) {
	ev, ok := ParseJS8("-12 0.40 1250 G4ABC: @ALLCALL HELLO WORLD IO91", 14.078, now)
	if !ok || ev.Callsign != "G4ABC" || ev.Target != "@ALLCALL" || ev.Grid != "IO91" {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if _, ok := ParseJS8("garbage", 14.078, now); ok {
		t.Fatal("garbage matched")
	}
}

func TestParseAPRS(t *testing.T) {
	ev, ok := ParseAPRS(`[0.4] G4XYZ-9>APRS,WIDE1-1:!5128.20N/00027.00W>Mobile on 2m`, "aprs", 144.8, now)
	if !ok || ev.Callsign != "G4XYZ-9" || ev.Lat == nil || ev.Lon == nil {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if math.Abs(*ev.Lat-51.47) > 0.001 || math.Abs(*ev.Lon+0.45) > 0.001 {
		t.Fatalf("pos %v %v", *ev.Lat, *ev.Lon)
	}
	ev, ok = ParseAPRS(`RS0ISS>APRS,TCPIP*:=5130.00N/00007.00W-ARISS`, "sat_aprs", 145.825, now)
	if !ok || ev.Lat == nil || *ev.Lon > 0 {
		t.Fatalf("west pos: %+v", ev)
	}
	if _, ok := ParseAPRS("Dire Wolf version 1.7", "aprs", 144.8, now); ok {
		t.Fatal("banner matched")
	}
}

func TestParseACARS(t *testing.T) {
	line := `{"timestamp":1766577600.25,"channel":0,"freq":131.725,"level":-22,"mode":"2","label":"H1","tail":"G-ABCD","flight":"BA1234","text":"METAR EGLL 241150Z 18008KT"}`
	ev, ok := ParseACARS(line, now)
	if !ok || ev.Tail != "G-ABCD" || ev.Flight != "BA1234" || ev.FreqMHz != 131.725 {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if _, ok := ParseACARS("not json", now); ok {
		t.Fatal("matched non-json")
	}
	if _, ok := ParseACARS("{broken", now); ok {
		t.Fatal("matched broken json")
	}
}

func TestHostileText(t *testing.T) {
	evil := `<script>alert(1)</script>`
	ev, ok := ParseFT8("000000 +1.0 +0.1 1000 ~  CQ "+evil, 14.074, now)
	if ok && !strings.Contains(ev.Message, "<script>") {
		t.Fatal("text must be stored verbatim")
	}
	ev, ok = ParseACARS(`{"text":"<img src=x onerror=1>\u0007\u0000x","flight":"A"}`, now)
	if !ok || strings.ContainsAny(ev.Message, "\x00\x07") || !strings.Contains(ev.Message, "<img") {
		t.Fatalf("hostile acars: %q", ev.Message)
	}
}

func TestParseADSB(t *testing.T) {
	raw := []byte(`{"now":1,"aircraft":[
	 {"hex":"400123","flight":"BAW5AB  ","alt_baro":35000,"gs":450.2,"track":270,"lat":52.0,"lon":0.4,"squawk":"7700","rssi":-18.2,"messages":120,"seen":1.5},
	 {"hex":"400999","alt_baro":"ground","gs":0},
	 {"flight":"nohex"}
	]}`)
	list, err := ParseADSB(raw, 51.4779, -0.0015, now)
	if err != nil || len(list) != 2 {
		t.Fatalf("err=%v n=%d", err, len(list))
	}
	if !list[0].Emergency || list[0].Flight != "BAW5AB" || list[0].AltFt != 35000 || list[0].DistKm < 50 {
		t.Fatalf("%+v", list[0])
	}
	if list[1].AltFt != 0 {
		t.Fatalf("ground alt %d", list[1].AltFt)
	}
	if _, err := ParseADSB([]byte("{"), 0, 0, now); err == nil {
		t.Fatal("expected error")
	}
}

func TestDistBearing(t *testing.T) {
	d, b := DistBearing(0, 0, 0, 1)
	if math.Abs(d-111.19) > 0.5 || math.Abs(b-90) > 0.1 {
		t.Fatalf("d=%v b=%v", d, b)
	}
}

func TestACARSDetails(t *testing.T) {
	line := `{"timestamp":1798178580.5,"freq":131.725,"channel":1,"level":-21.3,"error":1,"mode":"2","label":"H1","block_id":"5","ack":false,"tail":".G-ABCD","flight":"BA1234","msgno":"D12A","text":"POS N5128.2W00027.0 FL370","depa":"EGLL","dsta":"EDDF","eta":"1245"}`
	ev, ok := ParseACARS(line, time.Now())
	if !ok || ev.Tail != "G-ABCD" || ev.Meta["from"] != "EGLL" || ev.Meta["to"] != "EDDF" || ev.Meta["errors"] != "1" {
		t.Fatalf("%+v", ev)
	}
	if ev.Lat == nil || *ev.Lat < 51.469 || *ev.Lat > 51.471 || *ev.Lon < -0.451 || *ev.Lon > -0.449 {
		t.Fatalf("position %v %v", ev.Lat, ev.Lon)
	}
	for text, want := range map[string][2]float64{
		"N51282W000270,,":          {51.47, -0.45},
		"POS S33.9500,W018.6000/X": {-33.95, -18.6},
	} {
		if la, lo, ok := acars.Position(text); !ok || la-want[0] > 0.001 || want[0]-la > 0.001 || lo-want[1] > 0.001 || want[1]-lo > 0.001 {
			t.Errorf("%q gave %v %v %v", text, la, lo, ok)
		}
	}
	for _, text := range []string{"METAR EGLL 241150Z 18008KT", "N9999E99999", "FN1234/E12", "N5175.2W00027.0", ""} {
		if _, _, ok := acars.Position(text); ok {
			t.Errorf("%q is not a position", text)
		}
	}
}
