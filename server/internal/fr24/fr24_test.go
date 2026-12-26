package fr24

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/linsderos/linsder/server/internal/config"
)

func TestRepoTarget(t *testing.T) {
	cases := map[string][2]string{
		"amd64": {"linux-stable", "amd64"},
		"386":   {"linux-stable", "i386"},
		"arm64": {"raspberrypi-stable", "arm64"},
	}
	for goarch, want := range cases {
		s, a, err := RepoTarget(goarch)
		if err != nil || s != want[0] || a != want[1] {
			t.Errorf("RepoTarget(%s) = (%s,%s,%v), want %v", goarch, s, a, err, want)
		}
	}
	if _, _, err := RepoTarget("riscv64"); err == nil {
		t.Error("expected error for unsupported arch")
	}
}

func TestParsePackages(t *testing.T) {
	idx := `Package: dump978-fr24
Version: 1.0.4-0
Filename: pool/raspberrypi-stable/d/dump978-fr24/dump978-fr24_1.0.4-0_arm64.deb
SHA256: 1111111111111111111111111111111111111111111111111111111111111111

Package: fr24feed
Version: 1.0.57-1
Architecture: arm64
Filename: pool/raspberrypi-stable/f/fr24feed/fr24feed_1.0.57-1_arm64.deb
Size: 7013724
SHA256: 67AB7C998A4675DE572FF759F80B43E8CA0B22CF1985C19A8B09AD101584963A
Description: Flightradar24 Decoder & Feeder
 lets you effortlessly share ADS-B data.
`
	meta, err := parsePackages(idx)
	if err != nil {
		t.Fatalf("parsePackages failed: %v", err)
	}
	if meta.Version != "1.0.57-1" || meta.Arch != "arm64" || meta.Size != 7013724 || !strings.HasPrefix(meta.SHA256, "67ab7c") {
		t.Errorf("unexpected meta: %+v", meta)
	}
	bad := strings.ReplaceAll(idx, "pool/raspberrypi-stable/", "pool/../evil/")
	if _, err := parsePackages(bad); err == nil {
		t.Error("expected error for path traversal filename")
	}
	if _, err := parsePackages("Package: other\nVersion: 1\n"); err == nil {
		t.Error("expected error when fr24feed stanza is missing")
	}
}

func makeTestDeb(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	writeMember := func(name string, data []byte) {
		fmt.Fprintf(&ar, "%-16s%-12d%-6d%-6d%-8o%-10d`\n", name, 0, 0, 0, 0o100644, len(data))
		ar.Write(data)
		if len(data)%2 == 1 {
			ar.WriteByte('\n')
		}
	}
	writeMember("debian-binary/", []byte("2.0\n"))
	writeMember("data.tar.gz/", tgz.Bytes())
	return ar.Bytes()
}

func TestExtractDeb(t *testing.T) {
	elf := append([]byte("\x7fELF"), bytes.Repeat([]byte{0}, 64)...)
	lic := []byte("Flightradar24 license text")
	deb := makeTestDeb(t, map[string][]byte{
		"./usr/bin/fr24feed":                             elf,
		"./usr/share/fr24/licences/LICENSE.fr24feed.txt": lic,
	})
	gotBin, gotLic, err := extractDeb(deb)
	if err != nil {
		t.Fatalf("extractDeb failed: %v", err)
	}
	if !bytes.Equal(gotBin, elf) || !bytes.Equal(gotLic, lic) {
		t.Errorf("extracted contents mismatch")
	}
	if _, _, err := extractDeb([]byte("not a deb")); err == nil {
		t.Error("expected error for invalid archive")
	}
	badBin := makeTestDeb(t, map[string][]byte{"./usr/bin/fr24feed": []byte("not-elf")})
	if _, _, err := extractDeb(badBin); err == nil {
		t.Error("expected error for non-ELF payload")
	}
}

func TestCleanKeyAndRenderINI(t *testing.T) {
	if _, err := CleanKey("short"); err == nil {
		t.Error("expected short key rejection")
	}
	if _, err := CleanKey("0123456789abcdef\""); err == nil {
		t.Error("expected quote injection rejection")
	}
	if _, err := CleanKey("01234567\nabcdefgh"); err == nil {
		t.Error("expected newline injection rejection")
	}
	k, err := CleanKey("  0123456789abcdef  ")
	if err != nil || k != "0123456789abcdef" {
		t.Fatalf("CleanKey failed: %q %v", k, err)
	}
	ini, err := renderINI(config.FR24Config{
		Key: k, MLAT: true, BeastPort: 30005, AllowWebUI: false,
	}, "/tmp/linsder/fr24feed")
	if err != nil {
		t.Fatalf("renderINI failed: %v", err)
	}
	for _, want := range []string{
		`receiver="beast-tcp"`,
		`fr24key="0123456789abcdef"`,
		`host="127.0.0.1:30005"`,
		`bs="no"`,
		`raw="no"`,
		`mlat="yes"`,
		`mlat-without-gps="yes"`,
		`bind-interface="127.0.0.1"`,
		`logpath="/tmp/linsder/fr24feed"`,
	} {
		if !strings.Contains(ini, want) {
			t.Errorf("INI missing %s:\n%s", want, ini)
		}
	}
	iniOpen, err := renderINI(config.FR24Config{Key: k, MLAT: false, BeastPort: 31005, AllowWebUI: true}, "/tmp/f")
	if err != nil || !strings.Contains(iniOpen, `bind-interface="0.0.0.0"`) || !strings.Contains(iniOpen, `mlat="no"`) || !strings.Contains(iniOpen, `host="127.0.0.1:31005"`) {
		t.Errorf("unexpected open INI:\n%s (err=%v)", iniOpen, err)
	}
}

func TestParseMonitorAndDecoder(t *testing.T) {
	raw := []byte(`{
		"build_version": "1.0.57-1",
		"feed_alias": "T-TEST1",
		"feed_status": "connected",
		"feed_num_ac_tracked": "18",
		"feed_num_ac_adsb_tracked": 15,
		"feed_num_ac_non_adsb_tracked": "3",
		"fr24key": "secret0000000000",
		"rx_connected": "1",
		"last_rx_connect_status": "OK",
		"mlat-ok": "YES",
		"mlat-mode": "UDP",
		"mlat-number-seen": "7",
		"timing_source": "NTP",
		"timing_is_valid": "1"
	}`)
	st, ok := parseMonitorJSON(raw)
	if !ok {
		t.Fatal("parseMonitorJSON returned false")
	}
	if st.FeedStatus != "connected" || st.RadarCode != "T-TEST1" || !st.RxConnected ||
		st.TrackedAC != 18 || st.TrackedADSB != 15 || st.TrackedOther != 3 ||
		!st.MLATOk || st.MLATSeen != 7 || st.TimingSource != "NTP" || !st.TimingValid {
		t.Errorf("unexpected parsed stats: %+v", st)
	}

	txt := "feed_status=connected\nfeed_alias=T-TEST2\nrx_connected=1\nfeed_num_ac_tracked=9\nmlat-ok=YES\nmlat-number-seen=4\n"
	ds := parseDecoderTxt(txt)
	if ds.FeedStatus != "connected" || ds.RadarCode != "T-TEST2" || !ds.RxConnected || ds.TrackedAC != 9 || !ds.MLATOk || ds.MLATSeen != 4 {
		t.Errorf("unexpected decoder.txt stats: %+v", ds)
	}
}

func TestImportKeyAndRedact(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fr24feed.ini")
	if err := os.WriteFile(p, []byte("receiver=\"beast-tcp\"\nfr24key=\"abcd1234efgh5678\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ImportKeyFromINI(p)
	if err != nil || got != "abcd1234efgh5678" {
		t.Fatalf("ImportKeyFromINI = %q, %v", got, err)
	}
	if r := redactKey("using key abcd1234efgh5678 ok", got); strings.Contains(r, got) || !strings.Contains(r, "[redacted]") {
		t.Errorf("redactKey failed: %q", r)
	}
}
