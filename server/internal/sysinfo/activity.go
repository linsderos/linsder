package sysinfo

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxHistory = 180 // 15 min at 5 s interval

// HistoryPoint is one timestamped usage sample for Activity charts.
type HistoryPoint struct {
	T           int64   `json:"t"`
	CPU         float64 `json:"cpu"`
	MemPct      float64 `json:"mem_pct"`
	TempC       float64 `json:"temp_c"`
	NetRxKBps   float64 `json:"net_rx_kbps"`
	NetTxKBps   float64 `json:"net_tx_kbps"`
	DiskUsedPct float64 `json:"disk_used_pct"`
}

// FolderUsage reports persistent storage consumed inside one /data subfolder.
type FolderUsage struct {
	Name  string  `json:"name"`
	Label string  `json:"label"`
	Bytes int64   `json:"bytes"`
	MB    float64 `json:"mb"`
}

// ProcStat describes one active Linsder or radio decoder process.
type ProcStat struct {
	PID   int     `json:"pid"`
	Name  string  `json:"name"`
	RSSMB float64 `json:"rss_mb"`
	CPU   float64 `json:"cpu_pct"`
}

// ActivityReport is returned by GET /api/activity.
type ActivityReport struct {
	Status  Status         `json:"status"`
	History []HistoryPoint `json:"history"`
	Folders []FolderUsage  `json:"folders"`
	Procs   []ProcStat     `json:"procs"`
}

type memBreakdown struct {
	UsedMB      uint64
	TotalMB     uint64
	AvailMB     uint64
	CachedMB    uint64
	SwapUsedMB  uint64
	SwapTotalMB uint64
}

var (
	actMu        sync.Mutex
	history      []HistoryPoint
	prevNetRx    uint64
	prevNetTx    uint64
	prevNetAt    time.Time
	prevDiskRead uint64
	prevDiskWrt  uint64
	prevDiskAt   time.Time
	prevProcCPU  = map[int]uint64{}
	prevProcAt   time.Time

	folderMu      sync.Mutex
	cachedFolders []FolderUsage
	cachedDir     string
	cachedAt      time.Time
)

var trackedProcs = map[string]bool{
	"linsderd": true, "rtl_fm": true, "rtl_sdr": true, "readsb": true, "fr24feed": true,
	"acarsdec": true, "direwolf": true, "satdump": true, "decode_ft8": true,
	"js8decode": true, "wefaxdecode": true, "navtexdecode": true,
	"rttydecode": true, "cwdecode": true, "cloudflared": true,
}

func readMemory() memBreakdown {
	if runtime.GOOS != "linux" {
		return memBreakdown{}
	}
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return memBreakdown{}
	}
	return parseMeminfo(string(raw))
}

func parseMeminfo(text string) memBreakdown {
	var total, avail, cached, buffers, swapTotal, swapFree uint64
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			total = v
		case "MemAvailable:":
			avail = v
		case "Cached:":
			cached = v
		case "Buffers:":
			buffers = v
		case "SwapTotal:":
			swapTotal = v
		case "SwapFree:":
			swapFree = v
		}
	}
	if total == 0 {
		return memBreakdown{}
	}
	used := uint64(0)
	if total > avail {
		used = total - avail
	}
	swapUsed := uint64(0)
	if swapTotal > swapFree {
		swapUsed = swapTotal - swapFree
	}
	return memBreakdown{
		UsedMB:      used / 1024,
		TotalMB:     total / 1024,
		AvailMB:     avail / 1024,
		CachedMB:    (cached + buffers) / 1024,
		SwapUsedMB:  swapUsed / 1024,
		SwapTotalMB: swapTotal / 1024,
	}
}

func readLoadAvg() (l1, l5, l15 float64) {
	if runtime.GOOS != "linux" {
		return 0, 0, 0
	}
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, 0
	}
	return parseLoadAvg(string(raw))
}

func parseLoadAvg(text string) (l1, l5, l15 float64) {
	f := strings.Fields(text)
	if len(f) < 3 {
		return 0, 0, 0
	}
	l1, _ = strconv.ParseFloat(f[0], 64)
	l5, _ = strconv.ParseFloat(f[1], 64)
	l15, _ = strconv.ParseFloat(f[2], 64)
	return l1, l5, l15
}

func readCPUFreqMHz() float64 {
	if runtime.GOOS != "linux" {
		return 0
	}
	for _, p := range []string{
		"/sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq",
		"/sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq",
	} {
		raw, err := os.ReadFile(p)
		if err == nil {
			khz, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
			if err == nil && khz > 0 {
				return math.Round(khz/100) / 10
			}
		}
	}
	return 0
}

func readNetStats() (rxKBps, txKBps, rxTotalMB, txTotalMB float64) {
	if runtime.GOOS != "linux" {
		return 0, 0, 0, 0
	}
	raw, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0, 0, 0
	}
	rx, tx := parseNetDev(string(raw))
	now := time.Now()
	actMu.Lock()
	defer actMu.Unlock()
	if !prevNetAt.IsZero() && now.After(prevNetAt) {
		dt := now.Sub(prevNetAt).Seconds()
		if dt > 0.2 && rx >= prevNetRx && tx >= prevNetTx {
			rxKBps = float64(rx-prevNetRx) / 1024.0 / dt
			txKBps = float64(tx-prevNetTx) / 1024.0 / dt
		}
	}
	prevNetRx, prevNetTx, prevNetAt = rx, tx, now
	return round1(rxKBps), round1(txKBps), round1(float64(rx) / (1024 * 1024)), round1(float64(tx) / (1024 * 1024))
}

func parseNetDev(text string) (rxBytes, txBytes uint64) {
	for _, line := range strings.Split(text, "\n") {
		idx := strings.IndexByte(line, ':')
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		if name == "lo" || name == "" {
			continue
		}
		f := strings.Fields(line[idx+1:])
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rxBytes += r
		txBytes += t
	}
	return rxBytes, txBytes
}

func readDiskIO() (readKBps, writeKBps float64) {
	if runtime.GOOS != "linux" {
		return 0, 0
	}
	raw, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return 0, 0
	}
	rSec, wSec := parseDiskStats(string(raw))
	now := time.Now()
	actMu.Lock()
	defer actMu.Unlock()
	if !prevDiskAt.IsZero() && now.After(prevDiskAt) {
		dt := now.Sub(prevDiskAt).Seconds()
		if dt > 0.2 && rSec >= prevDiskRead && wSec >= prevDiskWrt {
			readKBps = float64(rSec-prevDiskRead) * 512.0 / 1024.0 / dt
			writeKBps = float64(wSec-prevDiskWrt) * 512.0 / 1024.0 / dt
		}
	}
	prevDiskRead, prevDiskWrt, prevDiskAt = rSec, wSec, now
	return round1(readKBps), round1(writeKBps)
}

func parseDiskStats(text string) (readSectors, writeSectors uint64) {
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		name := f[2]
		// Sum whole devices only (avoid double-counting partitions).
		isWhole := (strings.HasPrefix(name, "sd") && len(name) == 3) ||
			(strings.HasPrefix(name, "mmcblk") && !strings.Contains(name, "p")) ||
			(strings.HasPrefix(name, "nvme") && !strings.Contains(name, "p"))
		if !isWhole {
			continue
		}
		r, _ := strconv.ParseUint(f[5], 10, 64)
		w, _ := strconv.ParseUint(f[9], 10, 64)
		readSectors += r
		writeSectors += w
	}
	return readSectors, writeSectors
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

func fillDemoActivity(st *Status) {
	phase := float64(time.Now().Unix()) / 25.0
	if st.CPUPercent == 0 {
		st.CPUPercent = round1(22 + 12*math.Sin(phase) + 5*math.Cos(phase*2.3))
	}
	if st.TempC == 0 {
		st.TempC = round1(48 + 4*math.Sin(phase/3))
	}
	if st.CPUFreqMHz == 0 {
		st.CPUFreqMHz = 1400
	}
	if st.Load1 == 0 {
		st.Load1, st.Load5, st.Load15 = round1(st.CPUPercent/100*float64(st.CPUCores)), round1(0.42), round1(0.38)
	}
	if st.MemTotalMB == 0 {
		st.MemTotalMB = 2048
		st.MemUsedMB = uint64(310 + 35*math.Sin(phase/2))
		st.MemAvailMB = st.MemTotalMB - st.MemUsedMB
		st.MemCachedMB = 420
		st.SwapTotalMB = 1024
		st.SwapUsedMB = 24
	}
	if st.DiskTotalMB == 0 {
		st.DiskTotalMB = 14800
		st.DiskUsedMB = 1840
		st.DiskFreeMB = st.DiskTotalMB - st.DiskUsedMB
		st.DiskUsedPct = round1(float64(st.DiskUsedMB) / float64(st.DiskTotalMB) * 100)
	}
	if st.NetRxKBps == 0 {
		st.NetRxKBps = round1(18 + 12*math.Abs(math.Sin(phase*1.7)))
		st.NetTxKBps = round1(42 + 24*math.Abs(math.Cos(phase*1.3)))
		st.NetRxTotalMB, st.NetTxTotalMB = 148.6, 312.4
	}
	if st.DiskReadKBps == 0 {
		st.DiskReadKBps = round1(12 + 8*math.Abs(math.Sin(phase)))
		st.DiskWriteKBps = round1(45 + 30*math.Abs(math.Cos(phase*0.8)))
	}
	if st.WifiSignalDB == 0 {
		st.WifiSignalDB = -56
	}
	if st.LocalIP == "" || st.LocalIP == "127.0.0.1" {
		st.LocalIP = "192.0.2.20"
	}
}

func recordHistory(st Status) {
	now := time.Now().Unix()
	memPct := 0.0
	if st.MemTotalMB > 0 {
		memPct = round1(float64(st.MemUsedMB) / float64(st.MemTotalMB) * 100)
	}
	pt := HistoryPoint{
		T:           now,
		CPU:         round1(st.CPUPercent),
		MemPct:      memPct,
		TempC:       round1(st.TempC),
		NetRxKBps:   round1(st.NetRxKBps),
		NetTxKBps:   round1(st.NetTxKBps),
		DiskUsedPct: round1(st.DiskUsedPct),
	}
	actMu.Lock()
	defer actMu.Unlock()
	if st.DemoMode && len(history) == 0 {
		// Seed a 10-minute history so demo charts are immediately meaningful.
		for i := 120; i > 0; i-- {
			t := now - int64(i*5)
			ph := float64(t) / 25.0
			history = append(history, HistoryPoint{
				T:           t,
				CPU:         round1(22 + 11*math.Sin(ph) + 4*math.Cos(ph*2.1)),
				MemPct:      round1(15 + 2*math.Sin(ph/2)),
				TempC:       round1(48 + 3.5*math.Sin(ph/3)),
				NetRxKBps:   round1(14 + 10*math.Abs(math.Sin(ph*1.4))),
				NetTxKBps:   round1(38 + 20*math.Abs(math.Cos(ph*1.1))),
				DiskUsedPct: pt.DiskUsedPct,
			})
		}
	}
	if len(history) > 0 && now-history[len(history)-1].T < 2 {
		history[len(history)-1] = pt
		return
	}
	history = append(history, pt)
	if len(history) > maxHistory {
		history = history[len(history)-maxHistory:]
	}
}

// Activity returns the full monitoring report for GET /api/activity.
func Activity(dataDir string, st Status, demo bool) ActivityReport {
	actMu.Lock()
	hist := append([]HistoryPoint(nil), history...)
	actMu.Unlock()

	var procs []ProcStat
	if demo {
		procs = []ProcStat{
			{PID: 412, Name: "linsderd", RSSMB: round1(st.GoHeapMB + 18.4), CPU: 4.2},
			{PID: 589, Name: "rtl_fm", RSSMB: 6.8, CPU: 8.5},
			{PID: 590, Name: "wefaxdecode", RSSMB: 11.2, CPU: 6.1},
			{PID: 448, Name: "chronyd", RSSMB: 2.1, CPU: 0.1},
		}
	} else {
		procs = readProcs()
	}

	return ActivityReport{
		Status:  st,
		History: hist,
		Folders: FolderSizes(dataDir, false),
		Procs:   procs,
	}
}

// FolderSizes measures /data subdirectories (cached 60 s unless force == true).
func FolderSizes(dataDir string, force bool) []FolderUsage {
	folderMu.Lock()
	if !force && cachedDir == dataDir && time.Since(cachedAt) < 60*time.Second && cachedFolders != nil {
		out := append([]FolderUsage(nil), cachedFolders...)
		folderMu.Unlock()
		return out
	}
	folderMu.Unlock()

	known := []struct{ name, label string }{
		{"satdump", "Weather satellites"},
		{"radiofax", "Radiofax charts & WAV"},
		{"grib", "GRIB & Winlink vault"},
		{"db", "Signals & bulletins DB"},
		{"tle", "Satellite orbits"},
		{"feeds", "Space weather & prop"},
		{"config", "Settings"},
		{"fr24", "Flightradar24 feeder"},
	}
	seen := map[string]bool{}
	var out []FolderUsage
	for _, k := range known {
		seen[k.name] = true
		b := dirBytes(filepath.Join(dataDir, k.name))
		out = append(out, FolderUsage{
			Name:  k.name,
			Label: k.label,
			Bytes: b,
			MB:    round1(float64(b) / (1024 * 1024)),
		})
	}
	var other int64
	if entries, err := os.ReadDir(dataDir); err == nil {
		for _, e := range entries {
			if seen[e.Name()] {
				continue
			}
			other += dirBytes(filepath.Join(dataDir, e.Name()))
		}
	}
	if other > 0 {
		out = append(out, FolderUsage{
			Name:  "other",
			Label: "Other data",
			Bytes: other,
			MB:    round1(float64(other) / (1024 * 1024)),
		})
	}

	folderMu.Lock()
	cachedDir, cachedAt, cachedFolders = dataDir, time.Now(), append([]FolderUsage(nil), out...)
	folderMu.Unlock()
	return out
}

func dirBytes(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func readProcs() []ProcStat {
	if runtime.GOOS != "linux" {
		return []ProcStat{}
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return []ProcStat{}
	}
	now := time.Now()
	pageBytes := uint64(os.Getpagesize())
	const clkTck = 100.0 // standard Linux USER_HZ

	actMu.Lock()
	dt := now.Sub(prevProcAt).Seconds()
	old := prevProcCPU
	next := make(map[int]uint64, len(old))
	actMu.Unlock()

	var out []ProcStat
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || !e.IsDir() {
			continue
		}
		commB, err := os.ReadFile(filepath.Join("/proc", e.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(commB))
		if !trackedProcs[name] {
			continue
		}
		var rssMB float64
		if f, err := os.Open(filepath.Join("/proc", e.Name(), "statm")); err == nil {
			sc := bufio.NewScanner(f)
			if sc.Scan() {
				fl := strings.Fields(sc.Text())
				if len(fl) >= 2 {
					pages, _ := strconv.ParseUint(fl[1], 10, 64)
					rssMB = round1(float64(pages*pageBytes) / (1024 * 1024))
				}
			}
			_ = f.Close()
		}
		var cpuPct float64
		if statB, err := os.ReadFile(filepath.Join("/proc", e.Name(), "stat")); err == nil {
			if end := strings.LastIndexByte(string(statB), ')'); end > 0 {
				fl := strings.Fields(string(statB[end+1:]))
				if len(fl) >= 13 {
					utime, _ := strconv.ParseUint(fl[11], 10, 64)
					stime, _ := strconv.ParseUint(fl[12], 10, 64)
					tot := utime + stime
					next[pid] = tot
					if prev, ok := old[pid]; ok && dt > 0.2 && tot >= prev {
						cpuPct = round1(float64(tot-prev) / clkTck / dt * 100.0)
					}
				}
			}
		}
		out = append(out, ProcStat{PID: pid, Name: name, RSSMB: rssMB, CPU: cpuPct})
	}

	actMu.Lock()
	prevProcCPU, prevProcAt = next, now
	actMu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].CPU == out[j].CPU {
			return out[i].RSSMB > out[j].RSSMB
		}
		return out[i].CPU > out[j].CPU
	})
	return out
}
