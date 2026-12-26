package sysinfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseMeminfo(t *testing.T) {
	sample := `MemTotal:        1048576 kB
MemFree:          262144 kB
MemAvailable:     786432 kB
Buffers:           32768 kB
Cached:           131072 kB
SwapTotal:        524288 kB
SwapFree:         491520 kB
`
	m := parseMeminfo(sample)
	if m.TotalMB != 1024 || m.AvailMB != 768 || m.UsedMB != 256 || m.CachedMB != 160 || m.SwapTotalMB != 512 || m.SwapUsedMB != 32 {
		t.Fatalf("unexpected mem breakdown: %+v", m)
	}
}

func TestParseLoadNetDisk(t *testing.T) {
	l1, l5, l15 := parseLoadAvg("0.42 0.31 0.18 1/92 1234\n")
	if l1 != 0.42 || l5 != 0.31 || l15 != 0.18 {
		t.Fatalf("bad loadavg: %v %v %v", l1, l5, l15)
	}
	netSample := `Inter-|   Receive | Transmit
    lo: 999999 0 0 0 0 0 0 0 999999 0 0 0 0 0 0 0
  eth0: 2048 1 0 0 0 0 0 0 1024 1 0 0 0 0 0 0
 wlan0: 4096 1 0 0 0 0 0 0 2048 1 0 0 0 0 0 0
`
	rx, tx := parseNetDev(netSample)
	if rx != 6144 || tx != 3072 {
		t.Fatalf("bad netdev: rx=%d tx=%d", rx, tx)
	}
	diskSample := `   8       0 sda 1 0 100 0 1 0 200 0 0 0 0
   8       1 sda1 1 0 100 0 1 0 200 0 0 0 0
 179       0 mmcblk0 1 0 50 0 1 0 25 0 0 0 0
 179       1 mmcblk0p1 1 0 50 0 1 0 25 0 0 0 0
`
	rs, ws := parseDiskStats(diskSample)
	if rs != 150 || ws != 225 {
		t.Fatalf("bad diskstats: rs=%d ws=%d", rs, ws)
	}
}

func TestFolderSizes(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "radiofax", "chart1"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "radiofax", "chart1", "chart.png"), make([]byte, 4096), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "db"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "db", "signals.jsonl"), make([]byte, 1024), 0o644)

	list := FolderSizes(dir, true)
	found := map[string]int64{}
	for _, f := range list {
		found[f.Name] = f.Bytes
	}
	if found["radiofax"] != 4096 || found["db"] != 1024 {
		t.Fatalf("unexpected folder sizes: %+v", found)
	}
}
