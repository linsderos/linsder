package sysinfo

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Status struct {
	Hostname       string  `json:"hostname"`
	CPUModel       string  `json:"cpu_model"`
	CPUCores       int     `json:"cpu_cores"`
	CPUPercent     float64 `json:"cpu_percent"`
	CPUFreqMHz     float64 `json:"cpu_freq_mhz"`
	Load1          float64 `json:"load_1"`
	Load5          float64 `json:"load_5"`
	Load15         float64 `json:"load_15"`
	TempC          float64 `json:"temp_c"`
	MemUsedMB      uint64  `json:"mem_used_mb"`
	MemAvailMB     uint64  `json:"mem_avail_mb"`
	MemCachedMB    uint64  `json:"mem_cached_mb"`
	MemTotalMB     uint64  `json:"mem_total_mb"`
	SwapUsedMB     uint64  `json:"swap_used_mb"`
	SwapTotalMB    uint64  `json:"swap_total_mb"`
	DiskUsedPct    float64 `json:"disk_used_pct"`
	DiskTotalMB    uint64  `json:"disk_total_mb"`
	DiskUsedMB     uint64  `json:"disk_used_mb"`
	DiskFreeMB     uint64  `json:"disk_free_mb"`
	GoHeapMB       float64 `json:"go_heap_mb"`
	GoGoroutines   int     `json:"go_goroutines"`
	NetRxKBps      float64 `json:"net_rx_kbps"`
	NetTxKBps      float64 `json:"net_tx_kbps"`
	NetRxTotalMB   float64 `json:"net_rx_total_mb"`
	NetTxTotalMB   float64 `json:"net_tx_total_mb"`
	DiskReadKBps   float64 `json:"disk_read_kbps"`
	DiskWriteKBps  float64 `json:"disk_write_kbps"`
	UptimeSec      uint64  `json:"uptime_sec"`
	LocalIP        string  `json:"local_ip"`
	WifiSSID       string  `json:"wifi_ssid"`
	WifiSignalDB   int     `json:"wifi_signal_dbm"`
	RTLSDRFound    bool    `json:"rtlsdr_found"`
	RTLSDRModel    string  `json:"rtlsdr_model"`
	UTCTime        string  `json:"utc_time"`
	DemoMode       bool    `json:"demo_mode"`
	DataPersistent bool    `json:"data_persistent"`
}

var (
	prevIdle  uint64
	prevTotal uint64
	bootTime  = time.Now()
)

func Collect(dataDir string, demo bool) Status {
	host, _ := os.Hostname()
	if host == "" {
		host = "linsder"
	}
	st := Status{
		Hostname:     host,
		CPUModel:     readCPUModel(),
		CPUCores:     runtime.NumCPU(),
		CPUPercent:   readCPUPercent(),
		CPUFreqMHz:   readCPUFreqMHz(),
		TempC:        readThermalC(),
		UptimeSec:    readUptimeSec(),
		LocalIP:      detectLocalIP(),
		UTCTime:      time.Now().UTC().Format("15:04:05 UTC"),
		DemoMode:     demo,
		GoGoroutines: runtime.NumGoroutine(),
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	st.GoHeapMB = float64(ms.HeapAlloc) / (1024 * 1024)
	st.Load1, st.Load5, st.Load15 = readLoadAvg()

	st.DataPersistent = isPersistent(dataDir)
	mem := readMemory()
	st.MemUsedMB, st.MemTotalMB, st.MemAvailMB, st.MemCachedMB, st.SwapUsedMB, st.SwapTotalMB =
		mem.UsedMB, mem.TotalMB, mem.AvailMB, mem.CachedMB, mem.SwapUsedMB, mem.SwapTotalMB
	st.DiskUsedPct, st.DiskTotalMB, st.DiskUsedMB, st.DiskFreeMB = readDiskStats(dataDir)
	st.NetRxKBps, st.NetTxKBps, st.NetRxTotalMB, st.NetTxTotalMB = readNetStats()
	st.DiskReadKBps, st.DiskWriteKBps = readDiskIO()
	st.WifiSSID, st.WifiSignalDB = readWifiLink()
	st.RTLSDRFound, st.RTLSDRModel = detectRTLSDR(demo)

	if demo {
		fillDemoActivity(&st)
	}
	recordHistory(st)
	return st
}

// isPersistent is true when dir lives on a real disk rather than tmpfs/ramfs.
func isPersistent(dir string) bool {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return true // not linux: assume dev machine
	}
	defer f.Close()
	best, fstype := "", ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) < 3 {
			continue
		}
		mp := fl[1]
		if (dir == mp || strings.HasPrefix(dir, strings.TrimSuffix(mp, "/")+"/") || mp == "/") && len(mp) >= len(best) {
			best, fstype = mp, fl[2]
		}
	}
	return fstype != "tmpfs" && fstype != "ramfs" && fstype != "rootfs" && fstype != "overlay"
}

func readCPUModel() string {
	if runtime.GOOS != "linux" {
		return runtime.GOARCH
	}
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return runtime.GOARCH
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "model name") || strings.HasPrefix(line, "Model") { // PCs, then ARM boards
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				return strings.TrimSpace(parts[1])
			}
		}
	}
	return runtime.GOARCH
}

func readCPUPercent() float64 {
	if runtime.GOOS != "linux" {
		return 0
	}
	raw, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) == 0 {
		return 0
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 5 {
		return 0
	}
	var total, idle uint64
	for i := 1; i < len(fields); i++ {
		v, _ := strconv.ParseUint(fields[i], 10, 64)
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	defer func() {
		prevIdle = idle
		prevTotal = total
	}()
	if prevTotal == 0 || total <= prevTotal {
		return 0
	}
	dTotal := float64(total - prevTotal)
	dIdle := float64(idle - prevIdle)
	return (1.0 - dIdle/dTotal) * 100.0
}

func readThermalC() float64 {
	paths := []string{
		"/sys/class/thermal/thermal_zone0/temp",
		"/sys/class/hwmon/hwmon0/temp1_input",
		"/sys/class/hwmon/hwmon1/temp1_input",
	}
	for _, p := range paths {
		if raw, err := os.ReadFile(p); err == nil {
			v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
			if err == nil && v > 0 {
				if v > 1000 {
					return v / 1000.0
				}
				return v
			}
		}
	}
	return 0
}

func readMemoryMB() (used, total uint64) {
	if runtime.GOOS != "linux" {
		return 0, 0
	}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var memTotalKB, memAvailKB uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		v, _ := strconv.ParseUint(fields[1], 10, 64)
		switch fields[0] {
		case "MemTotal:":
			memTotalKB = v
		case "MemAvailable:":
			memAvailKB = v
		}
	}
	if memTotalKB == 0 {
		return 0, 0
	}
	return (memTotalKB - memAvailKB) / 1024, memTotalKB / 1024
}

func readDiskStats(path string) (pct float64, totalMB, usedMB, freeMB uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, 0, 0
	}
	total := st.Blocks * uint64(st.Bsize)
	avail := st.Bavail * uint64(st.Bsize)
	if total == 0 {
		return 0, 0, 0, 0
	}
	used := total - avail
	return (float64(used) / float64(total)) * 100.0, total / (1024 * 1024), used / (1024 * 1024), avail / (1024 * 1024)
}

func readUptimeSec() uint64 {
	if raw, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(raw))
		if len(fields) > 0 {
			if f, err := strconv.ParseFloat(fields[0], 64); err == nil {
				return uint64(f)
			}
		}
	}
	return uint64(time.Since(bootTime).Seconds())
}

func detectLocalIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	// Prefer wlan0 / eth0 non-loopback IPv4
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil {
				continue
			}
			ipStr := ipNet.IP.String()
			if strings.HasPrefix(iface.Name, "wlan") || strings.HasPrefix(iface.Name, "wl") {
				return ipStr
			}
			if fallback == "" {
				fallback = ipStr
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}

func readWifiLink() (string, int) {
	if runtime.GOOS != "linux" {
		return "", 0
	}
	out, err := exec.Command("iw", "dev", "wlan0", "link").Output()
	if err != nil {
		return "", 0
	}
	ssid := ""
	sig := 0
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "SSID:") {
			ssid = strings.TrimSpace(strings.TrimPrefix(line, "SSID:"))
		} else if strings.HasPrefix(line, "signal:") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				sig, _ = strconv.Atoi(parts[1])
			}
		}
	}
	return ssid, sig
}

func detectRTLSDR(demo bool) (bool, string) {
	if demo {
		return true, "RTL-SDR (simulated)"
	}
	if name, found, _ := FindReceiver(); found {
		return true, name
	}
	return false, "No RTL-SDR USB device detected"
}
