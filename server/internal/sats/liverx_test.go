package sats

import "testing"

func TestClassifyAndTelemetryParse(t *testing.T) {
	rec, q, _ := classifyMeteor(8.2, 0.25, 0.1)
	if !rec || q != "strong" {
		t.Fatalf("expected strong receiving, got rec=%v q=%s", rec, q)
	}
	rec, q, _ = classifyMeteor(9.0, 0.5, 8.0)
	if !rec || q != "overloaded" {
		t.Fatalf("expected overloaded, got rec=%v q=%s", rec, q)
	}
	rec, q, _ = classifyMeteor(0.2, 0.002, 0.0)
	if rec || q != "silent" {
		t.Fatalf("expected silent, got rec=%v q=%s", rec, q)
	}
	var rx LiveRX
	parseSatdumpTelemetry("[12:00:01] (I) SNR: 6.4 dB CADU: 142 SYNCED", &rx)
	if !rx.Receiving || rx.SignalDB != 6.4 || rx.FramesDecoded != 142 {
		t.Fatalf("unexpected parsed telemetry: %+v", rx)
	}
}
