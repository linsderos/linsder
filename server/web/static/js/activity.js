// System usage, remaining storage breakdown, active decoder processes, and 15-minute history charts.
import { S, h, fill, add, on, api, head, panel, action, tag, empty, num, span, hm, modeName, toast } from "./core.js";
import { lineChart } from "./charts.js";

let rep = null, box = null, lastLoad = 0;

const fmtMB = (mb) => mb >= 1024 ? num(mb / 1024, 2) + " GB" : num(mb, mb < 10 ? 1 : 0) + " MB";
const levelCls = (pct) => pct >= 90 ? "bad" : pct >= 75 ? "warn" : "good";
const levelTag = (pct, label) => tag(levelCls(pct), label);

function meterCard(title, value, sub, pct, note) {
  const clamped = Math.max(0, Math.min(100, pct || 0));
  return h("div", { class: "panel meter-card" },
    h("div", { class: "meter-head" }, h("span", { class: "stat-label" }, title), levelTag(clamped, num(clamped, 0) + "%")),
    h("div", { class: "meter-val" }, value),
    h("div", { class: "meter-track" }, h("i", { class: levelCls(clamped), style: { width: clamped + "%" } })),
    sub && h("div", { class: "muted small" }, sub),
    note && h("div", { class: "muted small" }, note));
}

async function load() {
  try {
    rep = await api("/api/activity");
    lastLoad = Date.now();
    draw();
  } catch (e) {
    if (box) fill(box, empty(e.message));
  }
}

const FOLDER_COLORS = {
  satdump: "#FF8A5B",
  radiofax: "#5CC8FF",
  grib: "#7BD389",
  db: "#FFB44C",
  tle: "#C49BFF",
  feeds: "#F2789F",
  config: "#8EA0B8",
  other: "#5A6E8C",
};

function draw() {
  if (S.view !== "activity" || !box || !rep) return;
  const y = rep.status || {};
  const hist = rep.history || [];
  const folders = rep.folders || [];
  const procs = rep.procs || [];
  const st = rep.stats || {};
  const r = rep.radio || {};

  const memPct = y.mem_total_mb ? y.mem_used_mb / y.mem_total_mb * 100 : 0;
  const swapPct = y.swap_total_mb ? y.swap_used_mb / y.swap_total_mb * 100 : 0;
  const tempPct = y.temp_c ? Math.min(100, Math.max(0, (y.temp_c - 20) / 70 * 100)) : 0;
  const totalDiskMB = y.disk_total_mb || (y.disk_used_mb + y.disk_free_mb) || 0;

  const cards = h("div", { class: "meter-grid" },
    meterCard("CPU usage", num(y.cpu_percent, 1) + "%", `${y.cpu_cores || 1} core(s)` + (y.cpu_freq_mhz ? ` · ${num(y.cpu_freq_mhz, 0)} MHz` : ""), y.cpu_percent || 0, `Load ${num(y.load_1, 2)} / ${num(y.load_5, 2)} / ${num(y.load_15, 2)}`),
    meterCard("Memory (RAM)", `${fmtMB(y.mem_used_mb)} / ${fmtMB(y.mem_total_mb)}`, `Available ${fmtMB(y.mem_avail_mb)} · Cache ${fmtMB(y.mem_cached_mb)}`, memPct, y.swap_total_mb ? `Swap/zram: ${fmtMB(y.swap_used_mb)} / ${fmtMB(y.swap_total_mb)} (${num(swapPct)}%)` : "No swap active"),
    meterCard("Remaining storage", fmtMB(y.disk_free_mb) + " free", totalDiskMB ? `${fmtMB(y.disk_used_mb)} used of ${fmtMB(totalDiskMB)}` : "", y.disk_used_pct || 0, y.data_persistent === false ? "Warning: temporary RAM storage" : "Persistent /data partition"),
    h("div", { class: "panel meter-card" },
      h("div", { class: "meter-head" }, h("span", { class: "stat-label" }, "Temperature & runtime"), tag(y.temp_c >= 75 ? "warn" : "good", y.temp_c ? num(y.temp_c, 1) + " °C" : "No sensor")),
      h("div", { class: "meter-val" }, span(y.uptime_sec || 0).replace(/ \d\d s$/, "")),
      h("div", { class: "meter-track" }, h("i", { class: y.temp_c >= 75 ? "warn" : "good", style: { width: tempPct + "%" } })),
      h("div", { class: "muted small" }, `Active: ${modeName(r.mode)} · Go heap ${num(y.go_heap_mb, 1)} MB · ${y.go_goroutines || 0} goroutines`),
      h("div", { class: "muted small" }, `Net Rx ${num(y.net_rx_kbps, 1)} / Tx ${num(y.net_tx_kbps, 1)} KB/s · Disk R ${num(y.disk_read_kbps, 1)} / W ${num(y.disk_write_kbps, 1)} KB/s`)));

  let charts = null;
  if (hist.length >= 2) {
    const x0 = hist[0].t, x1 = hist[hist.length - 1].t;
    const xTicks = [x0, Math.round((x0 + x1) / 2), x1];
    const maxNet = Math.max(20, ...hist.map((p) => Math.max(p.net_rx_kbps, p.net_tx_kbps)));
    const maxTemp = Math.max(60, Math.ceil((Math.max(...hist.map((p) => p.temp_c)) + 5) / 10) * 10);
    charts = h("div", { class: "two" },
      panel("CPU & RAM (last 15 min)", null, lineChart({
        series: [{ name: "CPU %", color: "#FFB44C", pts: hist.map((p) => [p.t, p.cpu]) }, { name: "RAM %", color: "#5CC8FF", pts: hist.map((p) => [p.t, p.mem_pct]) }],
        x0, x1, y0: 0, y1: 100, xTicks, yTicks: [0, 25, 50, 75, 100], fmtX: (v) => hm(v * 1000), fmtY: (v) => num(v, 0) + "%", label: "CPU and RAM percentage history",
      })),
      panel("Network & Temperature", null,
        lineChart({
          series: [{ name: "Rx KB/s", color: "#7BD389", pts: hist.map((p) => [p.t, p.net_rx_kbps]) }, { name: "Tx KB/s", color: "#C49BFF", pts: hist.map((p) => [p.t, p.net_tx_kbps]) }],
          x0, x1, y0: 0, y1: maxNet, xTicks, yTicks: [0, maxNet / 2, maxNet], fmtX: (v) => hm(v * 1000), fmtY: (v) => num(v, 0) + " KB/s", label: "Network throughput history",
        }),
        hist.some((p) => p.temp_c > 0) && h("div", { class: "spacer-top" }, lineChart({
          series: [{ name: "Temp °C", color: "#FF8A5B", pts: hist.map((p) => [p.t, p.temp_c]) }],
          x0, x1, y0: 20, y1: maxTemp, xTicks, yTicks: [20, Math.round((20 + maxTemp) / 2), maxTemp], fmtX: (v) => hm(v * 1000), fmtY: (v) => num(v, 0) + "°C", label: "CPU temperature history",
        }))));
  }

  const stackBase = totalDiskMB > 0 ? totalDiskMB : Math.max(1, folders.reduce((s, f) => s + f.mb, 0) + (y.disk_free_mb || 0));
  const stackBar = h("div", { class: "stack-bar", role: "img", "aria-label": "Storage usage breakdown" },
    folders.filter((f) => f.mb > 0).map((f) => h("span", { title: `${f.label}: ${fmtMB(f.mb)}`, style: { width: Math.max(0.6, f.mb / stackBase * 100) + "%", background: FOLDER_COLORS[f.name] || "#5A6E8C" } })));

  const storagePanel = panel("Storage breakdown (/data)", h("span", { class: "muted small" }, totalDiskMB ? `${fmtMB(y.disk_free_mb)} free of ${fmtMB(totalDiskMB)}` : ""),
    stackBar,
    h("div", { class: "table-wrap spacer-top" }, h("table", { class: "data-table compact" },
      h("thead", null, h("tr", null, h("th", null, "Area"), h("th", { class: "num" }, "Used"), h("th", { class: "num" }, "Share"))),
      h("tbody", null,
        folders.map((f) => h("tr", null,
          h("td", null, h("i", { class: "dot-swatch", style: { background: FOLDER_COLORS[f.name] || "#5A6E8C" } }), f.label, h("span", { class: "muted small" }, " /" + f.name)),
          h("td", { class: "num" }, fmtMB(f.mb)),
          h("td", { class: "num muted" }, num(f.mb / stackBase * 100, 1) + "%"))),
        h("tr", null,
          h("td", null, h("strong", null, "Free space remaining")),
          h("td", { class: "num" }, h("strong", null, fmtMB(y.disk_free_mb))),
          h("td", { class: "num" }, num((y.disk_free_mb || 0) / stackBase * 100, 1) + "%"))))));

  const procPanel = panel("Active processes & decoders", h("span", { class: "muted small" }, procs.length + " tracked"),
    procs.length ? h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" },
      h("thead", null, h("tr", null, h("th", { class: "num" }, "PID"), h("th", null, "Program"), h("th", { class: "num" }, "CPU"), h("th", { class: "num" }, "Memory"))),
      h("tbody", null, procs.map((p) => h("tr", null,
        h("td", { class: "num muted" }, p.pid),
        h("td", { class: "call-cell" }, p.name),
        h("td", { class: "num" }, num(p.cpu_pct, 1) + "%"),
        h("td", { class: "num" }, fmtMB(p.rss_mb)))))))
      : h("p", { class: "muted small" }, "Per-process /proc stats are available on Linux stations."));

  const byMode = st.by_mode || {};
  const countsPanel = panel("Decode & capture activity", null,
    h("div", { class: "stats" },
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Total signals"), h("div", { class: "stat-value" }, num(st.total_signals))),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Highlights"), h("div", { class: "stat-value" }, num(st.interesting))),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Live aircraft"), h("div", { class: "stat-value" }, num(st.active_flights))),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Sat passes"), h("div", { class: "stat-value" }, num(st.sat_passes))),
      ...Object.entries(byMode).map(([k, v]) => h("div", { class: "stat" }, h("div", { class: "stat-label" }, modeName(k)), h("div", { class: "stat-value" }, num(v))))),
    h("div", { class: "muted small" }, `Network total: Rx ${fmtMB(y.net_rx_total_mb)} · Tx ${fmtMB(y.net_tx_total_mb)} · Host ${y.hostname || "–"} · IP ${y.local_ip || "–"}` + (y.wifi_ssid ? ` · Wi-Fi ${y.wifi_ssid} (${y.wifi_signal_dbm} dBm)` : "")));

  fill(box, cards, charts, h("div", { class: "two" }, storagePanel, h("div", null, procPanel, countsPanel)));
}

export const activity = {
  id: "activity", label: "Activity",
  build(root) {
    box = h("div");
    add(root, [head("Activity & Usage", "Live CPU, memory, swap, remaining storage, network throughput, and active SDR decoders.", action("Refresh", "Refreshing…", load)), box]);
  },
  show() { load(); },
  tick() { if (Date.now() - lastLoad >= 5000) load(); }
};
on("status", () => { if (S.view === "activity" && Date.now() - lastLoad >= 4500) load(); });
