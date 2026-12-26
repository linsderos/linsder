// Live receiver, decoded signals and APRS.
import { S, $, h, fill, add, on, api, head, panel, chips, badge, empty, modeName, hms, stamp, num, now, span, station, distBearing, compass, tag, link, dayKey } from "./core.js";
import { GeoMap, drawStation } from "./map.js";

const HAS_SPECTRUM = new Set(["ft8", "js8", "aprs", "sat_aprs", "timesig", "radiofax", "navtex", "rtty", "cw", "hf_packet"]);

/* ---------- waterfall ---------- */
const STOPS = [[0, [16, 24, 38]], [0.25, [43, 47, 119]], [0.52, [176, 69, 122]], [0.78, [255, 180, 76]], [1, [255, 244, 220]]];
const LUT = new Uint8Array(768);
for (let i = 0; i < 256; i++) {
  const t = i / 255, k = Math.max(0, STOPS.findIndex((s, j) => j < 4 && t >= s[0] && t <= STOPS[j + 1][0])), a = STOPS[k], b = STOPS[k + 1], f = (t - a[0]) / (b[0] - a[0]);
  for (let c = 0; c < 3; c++) LUT[i * 3 + c] = a[1][c] + (b[1][c] - a[1][c]) * f;
}
let fall, note, scale, freq, meta, count, err, lastSpan;

function row(frame) {
  if (!fall || S.view !== "live" || !frame.bins || !frame.bins.length) return;
  note.hidden = true;
  const c = fall.getContext("2d"), w = fall.width, ht = fall.height, lo = (frame.noise_db ?? -92) - 4;
  c.drawImage(fall, 0, 0, w, ht - 1, 0, 1, w, ht - 1);
  const img = c.createImageData(w, 1);
  for (let x = 0; x < w; x++) {
    const v = Math.max(0, Math.min(255, Math.floor((frame.bins[Math.floor(x / w * frame.bins.length)] - lo) / 52 * 255))) * 3;
    img.data.set([LUT[v], LUT[v + 1], LUT[v + 2], 255], x * 4);
  }
  c.putImageData(img, 0, 0);
  if (lastSpan !== frame.span_khz) {
    lastSpan = frame.span_khz;
    fill(scale, h("span", null, "0"), h("span", null, num(frame.span_khz / 2, 1) + " kHz"), h("span", null, num(frame.span_khz, 1) + " kHz"));
  }
}

function status() {
  if (!freq || !S.status) return;
  const r = S.status.radio, [a, b = ""] = (r.freq_mhz || 0).toFixed(6).split(".");
  if (r.freq_mhz) fill(freq, a + "." + b.slice(0, 3) + " " + b.slice(3), h("span", { class: "freq-unit" }, " MHz"));
  else fill(freq, "Not listening");
  meta.textContent = r.label || modeName(r.mode);
  err.textContent = r.error || "";
  if (!HAS_SPECTRUM.has(r.mode)) { note.textContent = r.mode === "idle" ? "The spectrum appears here when the receiver runs" : modeName(r.mode) + " has no spectrum view"; note.hidden = false; } else if (/no spectrum|receiver runs/.test(note.textContent)) note.textContent = "Waiting for the first spectrum line";
  tick();
}
function tick() {
  const r = S.status && S.status.radio;
  if (count) count.textContent = r && r.next_switch ? (r.preempted ? "Until the pass ends: " : "Next change in ") + span((new Date(r.next_switch) - now()) / 1000) : "";
}

/* ---------- signals ---------- */
let mode = "all", good = false, find = "", body, more;
const match = (e) => (mode === "all" || e.mode === mode) && (!good || e.interesting) && (!find || [e.callsign, e.target, e.message, e.plain, e.flight, e.tail, e.grid].join(" ").toLowerCase().includes(find));

export function where(e) {
  const st = station();
  if (e.lat == null || e.lon == null) return "";
  const d = distBearing(st.lat, st.lon, e.lat, e.lon);
  return num(d.km) + " km " + compass(d.deg);
}
function signals(flash) {
  if (!body || S.view !== "live") return;
  const list = S.signals.filter(match);
  fill(body, list.slice(0, 200).map((e) => h("tr", { class: (e.id === flash ? "row-flash " : "") + (e.interesting ? "good-row" : "") },
    h("td", { class: "time-cell" }, dayKey(e.timestamp) === dayKey(now()) ? hms(e.timestamp) : stamp(e.timestamp)),
    h("td", null, badge(e.mode)),
    h("td", { class: "call-cell" }, e.flight || e.callsign || "–"),
    h("td", { class: "msg-cell", title: e.plain ? e.message : null }, e.plain || e.message, e.interesting && e.reason && h("div", { class: "reason-tag" }, "★ " + e.reason)),
    h("td", { class: "num" }, e.snr == null ? "–" : num(e.snr) + " dB"),
    h("td", { class: "num" }, where(e) || e.grid || "–"),
    h("td", { class: "num" }, e.freq_mhz ? e.freq_mhz.toFixed(3) : "–"))));
  more.textContent = list.length ? list.length + (list.length === 1 ? " signal" : " signals") + " kept in this view" : "Nothing here yet. Leave the patrol running, or clear the filters.";
}

export const live = {
  id: "live", label: "Live",
  build(root) {
    fall = h("canvas", { id: "waterfall", width: 512, height: 220, "aria-label": "Waterfall: newest line on top", role: "img" });
    note = h("div", { class: "waterfall-msg" }, "Waiting for the first spectrum line");
    scale = h("div", { class: "fall-scale" });
    freq = h("div", { class: "freq-readout" }); meta = h("span"); count = h("span"); err = h("span", { class: "hero-err" });
    const vit = h("dl", { class: "vitals vitals-link", "aria-label": "Computer", title: "Open Activity & Usage Monitor", onclick: () => { location.hash = "#activity"; } });
    on("status", () => {
      const y = S.status.sys;
      const freeTxt = y.disk_free_mb >= 1024 ? num(y.disk_free_mb / 1024, 1) + " GB" : (y.disk_free_mb ? num(y.disk_free_mb) + " MB" : "–");
      fill(vit, [
        ["CPU", num(y.cpu_percent) + "%"],
        ["RAM", y.mem_total_mb ? num(y.mem_used_mb / y.mem_total_mb * 100) + "%" : "–"],
        ["Free disk", freeTxt],
        ["Temp", y.temp_c ? num(y.temp_c) + " °C" : "–"],
        ["Receiver", y.rtlsdr_found ? "Connected" : "Missing"],
        ["Running", span(y.uptime_sec).replace(/ \d\d s$/, "")]
      ].map(([k, v]) => h("div", { class: "vital" }, h("dt", null, k), h("dd", null, v))));
    });
    body = h("tbody"); more = h("p", { class: "muted" });
    const search = h("input", { type: "search", placeholder: "Search call, flight or text", "aria-label": "Search signals", oninput: (e) => { find = e.target.value.trim().toLowerCase(); signals(); } });
    add(root, [
      h("section", { class: "hero", "aria-label": "Receiver" },
        h("div", { class: "hero-top" }, h("div", { class: "freq-block" }, freq, h("div", { class: "freq-meta" }, meta, count, err)), vit),
        h("div", { class: "waterfall-wrap" }, fall, note), scale),
      head("Signals", null, search,
        chips(() => [["all", "All"], ["ft8", "FT8"], ["js8", "JS8"], ["sat_aprs", "Sat packet"], ["aprs", "APRS"], ["acars", "ACARS"], ["radiofax", "Radiofax"], ["navtex", "NAVTEX"], ["rtty", "RTTY"], ["cw", "CW"]], () => mode, (v) => { mode = v; signals(); }, "Mode"),
        h("label", { class: "toggle-chip" }, h("input", { type: "checkbox", onchange: (e) => { good = e.target.checked; signals(); } }), "Highlights only"),
        h("a", { class: "btn btn-small", href: "/api/export/signals.csv" }, "Download CSV")),
      h("div", { class: "table-wrap" }, h("table", { class: "data-table" }, h("thead", null, h("tr", null, h("th", null, "Time"), h("th", null, "Mode"), h("th", null, "From"), h("th", null, "Message"), h("th", { class: "num" }, "SNR"), h("th", { class: "num" }, "Where"), h("th", { class: "num" }, "MHz"))), body)),
      more]);
    status();
  },
  show() { status(); signals(); },
  tick
};
on("status", status); on("radio", status); on("spectrum", row); on("signal", (e) => signals(e.id)); on("data", () => signals()); on("timemode", () => signals());

/* ---------- APRS ---------- */
let amap, abody, ainfo;
const packets = () => S.signals.filter((e) => e.mode === "aprs" || e.mode === "sat_aprs");
function aprsDraw() {
  if (S.view !== "aprs" || !amap) return;
  const list = packets();
  ainfo.textContent = new Set(list.filter((e) => e.lat != null).map((e) => e.callsign)).size + " stations on the map";
  fill(abody, list.length ? list.slice(0, 80).map((e) => h("tr", null, h("td", { class: "time-cell" }, stamp(e.timestamp)), h("td", null, badge(e.mode)), h("td", { class: "call-cell" }, e.callsign || "–"),
    h("td", { class: "msg-cell" }, e.message, e.meta && e.meta.satellite && h("div", { class: "reason-tag" }, "through " + e.meta.satellite)), h("td", { class: "num" }, where(e) || "–"))) : h("tr", null, h("td", { colspan: 5 }, "No packets yet")));
  amap.redraw();
}
export const aprs = {
  id: "aprs", label: "APRS",
  build(root) {
    const st = station();
    amap = new GeoMap({ lat: st.lat, lon: st.lon, span: 9, label: "Map of APRS stations", draw(c, m) {
      const seen = new Set();
      for (const e of packets()) {
        if (e.lat == null || seen.has(e.callsign)) continue;
        seen.add(e.callsign);
        const [x, y] = m.xy(e.lat, e.lon), sat = e.mode === "sat_aprs";
        c.fillStyle = sat ? "#5CC8FF" : "#7BD389";
        c.beginPath(); if (sat) { c.moveTo(x, y - 6); c.lineTo(x + 6, y); c.lineTo(x, y + 6); c.lineTo(x - 6, y); } else c.arc(x, y, 4.5, 0, 7);
        c.fill();
        m.text(c, e.callsign, x + 8, y + 4);
        m.hits.push({ x, y, label: e.callsign + ", " + where(e) + ", " + stamp(e.timestamp) });
      }
      drawStation(c, m, station());
    } });
    abody = h("tbody"); ainfo = h("span", { class: "muted" });
    add(root, [head("APRS", "Positions and short messages on 144.800 MHz, and packets relayed by satellites. Circles came by land, diamonds through a satellite.", ainfo),
      h("div", { class: "panel map-panel" }, amap.node),
      h("div", { class: "table-wrap" }, h("table", { class: "data-table" }, h("thead", null, h("tr", null, h("th", null, "Time"), h("th", null, "Heard on"), h("th", null, "From"), h("th", null, "Packet"), h("th", { class: "num" }, "Where"))), abody))]);
  },
  show: aprsDraw
};
on("signal", aprsDraw); on("data", aprsDraw); on("timemode", aprsDraw);
