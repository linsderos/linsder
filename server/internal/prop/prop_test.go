package prop

import (
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/store"
)

func TestBuildLocalOfflineReports(t *testing.T) {
	now := time.Now().UTC()
	snr1, snr2, snr3 := -12.0, -4.0, 15.0
	sigs := []store.SignalEvent{
		{Timestamp: now, Mode: "ft8", FreqMHz: 14.074, Callsign: "G4ABC", Grid: "IO91", SNR: &snr1, Message: "CQ G4ABC IO91"},
		{Timestamp: now, Mode: "js8", FreqMHz: 14.078, Callsign: "DL1XYZ", SNR: &snr2, Message: "@ALLCALL WX OK"},
		{Timestamp: now, Mode: "navtex", FreqMHz: 0.518, Callsign: "IB42", SNR: &snr3, Message: "GALE WARNING"},
		{Timestamp: now, Mode: "acars", FreqMHz: 131.725, Callsign: "BAW123", Message: "ignored VHF"},
	}
	d := BuildLocal(sigs, "KN30")
	if !d.Offline || d.UploadEnabled || len(d.Spots) != 3 {
		t.Fatalf("unexpected local report: offline=%v upload=%v spots=%d", d.Offline, d.UploadEnabled, len(d.Spots))
	}
	if len(d.Bands) != 2 || d.Bands[0].Band != "20m/HF" || d.Bands[0].Count != 2 || *d.Bands[0].BestSNR != -4.0 {
		t.Fatalf("unexpected band summary: %+v", d.Bands)
	}
	for _, sp := range d.Spots {
		if sp.Source != "local_rf" || sp.Receiver != "KN30" {
			t.Fatalf("unexpected spot source/rx: %+v", sp)
		}
	}
}
