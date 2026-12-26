package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/acars"
	"github.com/linsderos/linsder/server/internal/auth"
	"github.com/linsderos/linsder/server/internal/bulletins"
	"github.com/linsderos/linsder/server/internal/clock"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/fr24"
	"github.com/linsderos/linsder/server/internal/grib"
	"github.com/linsderos/linsder/server/internal/power"
	"github.com/linsderos/linsder/server/internal/prop"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/radiofax"
	"github.com/linsderos/linsder/server/internal/sats"
	"github.com/linsderos/linsder/server/internal/spacewx"
	"github.com/linsderos/linsder/server/internal/store"
	"github.com/linsderos/linsder/server/internal/tunnel"
)

type rig struct {
	h   http.Handler
	cfg *config.Manager
	st  *store.Store
	tok string
}

func newRig(t *testing.T) *rig {
	dir := t.TempDir()
	t.Setenv("LINSDER_INITIAL_PASSWORD", "linsder")
	cfg, err := config.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	// A new station shows nothing to visitors; most tests here look at a station that is open to them.
	if cfg.Get().Security.PublicShowcase {
		t.Error("a new station is open to visitors")
	}
	if err := cfg.Update(func(c *config.Config) { c.Security.PublicShowcase = true }); err != nil {
		t.Fatal(err)
	}
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	orch := radio.New(cfg, st, true, dir)
	radio.RegisterBuiltin(orch)
	sv := sats.New(cfg, st, orch, dir, true)
	clk := clock.New(cfg, true)
	clock.Register(orch, clk)
	pw := power.New(dir, true, power.Deps{Config: func() config.PowerConfig { return cfg.Get().Power }, Zone: func() *time.Location { return time.UTC },
		Busy: func() string { return "" }, Passes: func() []power.Pass { return nil }, Changed: func() {}, Log: func(string) {}})
	fax := radiofax.New(cfg, st, orch, dir, true, radiofax.SchedulerDeps{})
	radiofax.Register(orch, fax)
	bul := bulletins.New(cfg, st, orch, dir)
	bulletins.Register(orch, bul)
	gb := grib.New(cfg, st, dir, true, nil)
	grib.RegisterPacket(orch)
	pr := prop.New(cfg, st)
	fr := fr24.New(cfg, orch.Log, dir, dir, true, func() string { return orch.Status().Mode }, func() (string, bool) { return "192.0.2.20", true }, nil)
	a := auth.NewService(cfg)
	s := NewServer(cfg, st, a, orch, sv, tunnel.New(cfg, orch.Log, "80"), Extras{
		Clock: clk, Weather: spacewx.New(dir, func(string) {}), Power: pw, Radiofax: fax, Bulletins: bul, Grib: gb, Prop: pr, FR24: fr,
	}, dir, "", true)
	return &rig{h: s.Handler(), cfg: cfg, st: st, tok: a.IssueToken(3600e9)}
}

func (r *rig) do(method, path, body string, admin bool, hdr map[string]string) (int, string) {
	q := httptest.NewRequest(method, path, strings.NewReader(body))
	q.Header.Set("X-Linsder", "1")
	if admin {
		q.Header.Set("Authorization", "Bearer "+r.tok)
	}
	for k, v := range hdr {
		if k == "RemoteAddr" {
			q.RemoteAddr = v
			continue
		}
		q.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, q)
	return w.Code, w.Body.String()
}

// With "password for everything", nothing but the page itself and the sign-in may answer.
func TestLocked(t *testing.T) {
	r := newRig(t)
	_ = r.cfg.Update(func(c *config.Config) { c.Security.PublicShowcase = false })
	reads := []string{"/api/status", "/api/activity", "/api/radiofax", "/media/radiofax/a/chart.png", "/api/bulletins",
		"/api/export/bulletins.csv", "/api/export/bulletins.txt", "/api/grib", "/api/grib/a/download", "/api/prop",
		"/api/signals", "/api/aircraft", "/api/passes", "/api/passes/active", "/api/stats", "/api/events", "/media/sat/a/b.png", "/api/time", "/api/clock",
		"/api/satellites", "/api/satellites/live", "/api/satellites/25544/track", "/api/passes/x/path", "/api/sky", "/api/spaceweather", "/api/air",
		"/api/acars", "/api/range", "/api/export/signals.csv", "/api/export/aircraft.csv", "/api/config", "/api/logs", "/api/power", "/api/fr24"}
	for _, p := range reads {
		if c, _ := r.do("GET", p, "", false, nil); c != 401 {
			t.Errorf("GET %s answered %d without a password", p, c)
		}
	}
	writes := []string{"/api/clock/check", "/api/clock/listen", "/api/clock/stop", "/api/tle/check", "/api/passes/active/stop",
		"/api/radiofax/capture", "/api/radiofax/stop", "/api/radiofax/x/reprocess", "/api/bulletins/listen", "/api/bulletins/stop",
		"/api/grib/upload", "/api/hfpacket/listen", "/api/hfpacket/stop", "/api/prop/refresh",
		"/api/fr24/install", "/api/fr24/uninstall", "/api/fr24/import-key", "/api/fr24/restart",
		"/api/spaceweather/refresh", "/api/mode", "/api/password", "/api/tunnel/restart", "/api/system/reboot", "/api/system/shutdown", "/api/power/plan", "/api/power/cancel"}
	_ = r.cfg.Update(func(c *config.Config) { c.Security.PublicShowcase = true })
	for _, p := range writes {
		if c, _ := r.do("POST", p, "{}", false, nil); c != 401 {
			t.Errorf("POST %s answered %d to a visitor", p, c)
		}
		if c, _ := r.do("POST", p, "{}", true, map[string]string{"X-Linsder": ""}); c != 403 {
			t.Errorf("POST %s answered %d without the anti-forgery header", p, c)
		}
	}
	if _, b := r.do("GET", "/api/status", "", false, nil); !strings.Contains(b, `"default_password":false`) {
		t.Error("visitors are told that the factory password is in use")
	}
}

func TestRemoteSignIn(t *testing.T) {
	r := newRig(t)
	via := map[string]string{"CF-Connecting-IP": "203.0.113.9", "RemoteAddr": "127.0.0.1:5000"}
	if c, b := r.do("POST", "/api/login", `{"password":"linsder"}`, false, via); c != 403 || !strings.Contains(b, "home network") {
		t.Errorf("factory password through the tunnel: %d %s", c, b)
	}
	if c, _ := r.do("POST", "/api/login", `{"password":"linsder"}`, false, nil); c != 200 {
		t.Errorf("factory password at home: %d", c)
	}
	if err := r.cfg.SetPassword("a much better one"); err != nil {
		t.Fatal(err)
	}
	if c, _ := r.do("POST", "/api/login", `{"password":"a much better one"}`, false, via); c != 200 {
		t.Errorf("own password through the tunnel: %d", c)
	}
	// Invented forwarding headers must not reset the guess counter.
	last := 0
	for i := 0; i < 12; i++ {
		last, _ = r.do("POST", "/api/login", `{"password":"x"}`, false, map[string]string{"CF-Connecting-IP": "198.51.100." + string(rune('1'+i%9)), "X-Forwarded-For": "1.2.3.4", "RemoteAddr": "192.168.1.66:4000"})
	}
	if last != 429 {
		t.Errorf("guess limit was bypassed: %d", last)
	}
}

func TestSettings(t *testing.T) {
	r := newRig(t)
	for _, b := range []string{`{"time":{"zone":"Mars/Base"}}`, `{"time":{"zone":"../etc"}}`, `{"time":{"ntp_servers":["a b"]}}`, `{"time":{"ntp_servers":["-x"]}}`, `{"time":{"radio_station":"x"}}`,
		`{"feeds":{"tle_hours":1}}`, `{"feeds":{"space_weather_min":1}}`, `{"tunnel":{"mode":"token"}}`, `{"tunnel":{"token":"nonsense"}}`} {
		if c, _ := r.do("PUT", "/api/config", b, true, nil); c != 400 {
			t.Errorf("%s answered %d", b, c)
		}
	}
	if c, b := r.do("PUT", "/api/config", `{"time":{"zone":"Asia/Tokyo"},"feeds":{"tle_hours":12,"capture_satellites":[]}}`, true, nil); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	if c := r.cfg.Get(); c.Time.Zone != "Asia/Tokyo" || c.Feeds.TLEHours != 12 || len(c.Feeds.Capture) != 0 || len(c.Time.NTPServers) != 4 {
		t.Errorf("%+v %+v", c.Time, c.Feeds)
	}
}

func TestPower(t *testing.T) {
	r := newRig(t)
	for _, b := range []string{`{"action":"format"}`, `{"action":"sleep","in_min":-1}`, `{"action":"sleep","at":"2020-01-01T00:00:00Z"}`, `{"action":"sleep","in_min":99999}`,
		`{"action":"sleep","wake_in_min":0.2}`, `{"action":"shutdown","wake_in_min":60000}`} {
		if c, _ := r.do("POST", "/api/power/plan", b, true, nil); c != 400 {
			t.Errorf("%s answered %d", b, c)
		}
	}
	if c, _ := r.do("POST", "/api/power/plan", `{"action":"sleep","wake_for_pass":true}`, true, nil); c != 409 {
		t.Errorf("waking for a pass that does not exist: %d", c)
	}
	if c, b := r.do("POST", "/api/power/plan", `{"action":"sleep","in_min":30,"wake_in_min":120}`, true, nil); c != 200 || !strings.Contains(b, `"plan":{"action":"sleep"`) || !strings.Contains(b, `"wake":`) {
		t.Fatalf("%d %s", c, b)
	}
	if _, b := r.do("GET", "/api/status", "", false, nil); !strings.Contains(b, `"plan":{"action":"sleep"`) || !strings.Contains(b, `"percent":`) {
		t.Error("the plan is missing from the status")
	}
	if c, b := r.do("POST", "/api/power/cancel", "{}", true, nil); c != 200 || strings.Contains(b, `"plan"`) {
		t.Errorf("cancel: %d", c)
	}
	for _, b := range []string{`{"power":{"sleep_at":"7pm"}}`, `{"power":{"days":[9]}}`, `{"power":{"low_percent":80}}`, `{"power":{"low_action":"x"}}`, `{"power":{"sleep_at":"07:00"}}`} {
		if c, _ := r.do("PUT", "/api/config", b, true, nil); c != 400 {
			t.Errorf("%s answered %d", b, c)
		}
	}
	if c, b := r.do("PUT", "/api/config", `{"power":{"schedule_on":true,"sleep_at":"01:15","days":[]}}`, true, nil); c != 200 {
		t.Fatalf("%d %s", c, b)
	}
	if p := r.cfg.Get().Power; !p.ScheduleOn || p.SleepAt != "01:15" || p.WakeAt != "07:00" || len(p.Days) != 0 || p.LowPercent != 5 {
		t.Errorf("%+v", p)
	}
}

func TestPagesAndExport(t *testing.T) {
	r := newRig(t)
	r.st.AddSignal(store.SignalEvent{Mode: "aprs", Callsign: "=HYPERLINK(1)", Message: "-1+cmd|' /C calc'!A0", Target: "@x"})
	_, b := r.do("GET", "/api/export/signals.csv", "", false, nil)
	if !strings.Contains(b, "'=HYPERLINK") || !strings.Contains(b, "'-1+cmd") || !strings.Contains(b, "'@x") {
		t.Errorf("formula left active:\n%s", b)
	}
	c, b := r.do("GET", "/api/sky", "", false, nil)
	var sky struct {
		Curve    []any
		Events   []any
		Subsolar struct{ Lat, Lon float64 }
	}
	if json.Unmarshal([]byte(b), &sky) != nil || c != 200 || len(sky.Curve) != 73 || len(sky.Events) < 50 || sky.Subsolar.Lat > 24 || sky.Subsolar.Lat < -24 {
		t.Errorf("sky %d %.200s", c, b)
	}
	if c, _ := r.do("GET", "/api/satellites/abc/track", "", false, nil); c != 400 {
		t.Errorf("track %d", c)
	}
	if c, _ := r.do("POST", "/api/clock/listen", `{"station":"rwm-9996"}`, true, nil); c != 200 {
		t.Errorf("listen %d", c)
	}
	if c, _ := r.do("POST", "/api/clock/listen", `{"station":"../x"}`, true, nil); c != 400 {
		t.Errorf("listen bad %d", c)
	}
}

func TestACARSRange(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at := func(lat float64, errors string, hours int) acars.Message {
		lon := -0.4
		return acars.Message{Lat: &lat, Lon: &lon, Errors: errors, Time: now.Add(time.Duration(-hours) * time.Hour)}
	}
	since := now.Add(-24 * time.Hour)
	far := []acars.Message{at(52.8, "", 1), at(53, "", 1), at(53.5, "", 1), at(54, "3", 1), at(54.2, "", 30), at(80, "", 1), {Time: now}}
	if km := acarsRange(far, 51.5, -0.4, since); km < 220 || km > 225 {
		t.Errorf("%v km: misread, old and impossible positions do not count", km)
	}
	if km := acarsRange([]acars.Message{at(51.6, "", 1), at(51.7, "", 1), at(54, "", 1)}, 51.5, -0.4, since); km != 0 {
		t.Errorf("%v km from a single message", km)
	}
}

func TestHFAndActivity(t *testing.T) {
	r := newRig(t)
	for _, p := range []string{"/api/activity", "/api/radiofax", "/api/bulletins", "/api/grib", "/api/prop"} {
		if c, b := r.do("GET", p, "", false, nil); c != 200 {
			t.Errorf("GET %s answered %d: %.120s", p, c, b)
		}
	}
	if c, _ := r.do("GET", "/media/radiofax/..%2Fdb/chart.png", "", false, nil); c != 400 && c != 404 {
		t.Errorf("traversal answered %d", c)
	}
	if c, _ := r.do("GET", "/media/radiofax/x/raw.u8", "", false, nil); c != 404 {
		t.Errorf("raw.u8 should not be served directly, got %d", c)
	}
	if c, _ := r.do("PUT", "/api/config", `{"radiofax":{"default_ioc":999}}`, true, nil); c != 400 {
		t.Errorf("bad radiofax IOC answered %d", c)
	}
	if c, _ := r.do("PUT", "/api/config", `{"radiofax":{"auto_capture":false,"save_wav":false,"max_storage_mb":300},"prop":{"enabled":false}}`, true, nil); c != 200 {
		t.Errorf("valid HF config patch answered %d", c)
	}
	if c := r.cfg.Get(); c.Radiofax.AutoCapture || c.Radiofax.SaveWAV || c.Radiofax.MaxStorageMB != 300 || c.Prop.Enabled {
		t.Errorf("HF config did not persist: %+v %+v", c.Radiofax, c.Prop)
	}
}

func TestFR24EndpointsAndMasking(t *testing.T) {
	r := newRig(t)
	if c, b := r.do("GET", "/api/fr24", "", false, nil); c != 200 || !strings.Contains(b, `"configured":false`) {
		t.Fatalf("GET /api/fr24 answered %d: %s", c, b)
	}
	for _, bad := range []string{
		`{"fr24":{"key":"short"}}`,
		`{"fr24":{"key":"0123456789ab\"cd"}}`,
		`{"fr24":{"beast_port":80}}`,
		`{"fr24":{"beast_port":30005,"avr_port":30005}}`,
	} {
		if c, _ := r.do("PUT", "/api/config", bad, true, nil); c != 400 {
			t.Errorf("PUT /api/config %s answered %d, want 400", bad, c)
		}
	}
	if c, b := r.do("PUT", "/api/config", `{"fr24":{"enabled":true,"key":"0123456789abcdef","mlat":true,"beast_lan":true,"beast_port":30005,"avr_port":30002}}`, true, nil); c != 200 {
		t.Fatalf("valid FR24 config failed: %d %s", c, b)
	} else if strings.Contains(b, "0123456789abcdef") || !strings.Contains(b, `"key":"configured"`) {
		t.Errorf("PUT /api/config leaked fr24 key: %s", b)
	}
	if _, b := r.do("GET", "/api/config", "", true, nil); strings.Contains(b, "0123456789abcdef") || !strings.Contains(b, `"key":"configured"`) {
		t.Errorf("GET /api/config leaked fr24 key: %s", b)
	}
	if _, b := r.do("GET", "/api/fr24", "", false, nil); strings.Contains(b, "0123456789abcdef") || !strings.Contains(b, `"configured":true`) {
		t.Errorf("GET /api/fr24 leaked fr24 key: %s", b)
	}
	if c, _ := r.do("POST", "/api/fr24/install", "{}", true, nil); c != 202 {
		t.Errorf("POST /api/fr24/install answered %d, want 202", c)
	}
	if c, _ := r.do("POST", "/api/fr24/restart", "{}", true, nil); c != 200 {
		t.Errorf("POST /api/fr24/restart answered %d, want 200", c)
	}
	if c, b := r.do("POST", "/api/fr24/uninstall", "{}", true, nil); c != 200 || !strings.Contains(b, `"enabled":false`) {
		t.Errorf("POST /api/fr24/uninstall answered %d: %s", c, b)
	}
}
