// Aircraft (ADS-B) and airline messages (ACARS).
import { S, h, fill, add, on, api, head, panel, chips, stat, tag, empty, hms, hm, stamp, num, ago, station, distBearing, compass, toast, link } from "./core.js";
import { GeoMap, drawStation } from "./map.js";
import { rangeChart, lineChart, barChart } from "./charts.js";
import { where } from "./live.js";
import { createFR24Summary, refreshFR24 } from "./fr24.js";

const SQUAWK = { 7500: "Unlawful interference", 7600: "Radio failure", 7700: "Emergency" };
const CAT = { A1: "Light aircraft", A2: "Small aircraft", A3: "Large aircraft", A4: "High-vortex large", A5: "Heavy aircraft", A6: "High performance", A7: "Helicopter", B1: "Glider", B2: "Balloon", B4: "Ultralight", B6: "Drone", C1: "Emergency vehicle", C2: "Service vehicle" };

let map, body, info, side, seen, range, detail = { trails: {}, seen: [] }, reach = null, days = 7, outline = true, pick = null, sort = "dist", trails = true, labels = true, last = 0;
const name = (a) => a.flight || a.hex.toUpperCase();
const height = (a) => a.on_ground ? "ground" : a.alt_ft ? a.alt_ft.toLocaleString("en-GB") : "–";
const climb = (a) => Math.abs(a.climb_fpm || 0) < 200 ? "" : a.climb_fpm > 0 ? " ↑" : " ↓";

function plane(c, x, y, deg, color, size, heli) {
  c.save(); c.translate(x, y); c.rotate((deg || 0) * Math.PI / 180); c.scale(size, size);
  c.fillStyle = color; c.strokeStyle = "#0E1623"; c.lineWidth = 1.2;
  c.beginPath();
  if (heli) { c.arc(0, 0, 4, 0, 7); c.rect(-0.8, 2, 1.6, 8); c.rect(-8, -0.8, 16, 1.6); }
  else for (const [i, p] of [[0, -9], [1.6, -5], [1.6, -1.5], [9, 3], [9, 5], [1.6, 2.8], [1.3, 6.5], [3.6, 8.5], [3.6, 9.8], [0, 9], [-3.6, 9.8], [-3.6, 8.5], [-1.3, 6.5], [-1.6, 2.8], [-9, 5], [-9, 3], [-1.6, -1.5], [-1.6, -5]].entries()) i ? c.lineTo(...p) : c.moveTo(...p);
  c.closePath(); c.stroke(); c.fill(); c.restore();
}
function drawAir(c, m) {
  const st = station(), spot = (km, deg) => { const k = 180 / Math.PI / 6371 * km, r = deg * Math.PI / 180, lat = st.lat + k * Math.cos(r); return [lat, st.lon + k * Math.sin(r) / Math.cos((st.lat + lat) / 2 * Math.PI / 180)]; };
  c.setLineDash([3, 4]); c.strokeStyle = "#33486A"; c.lineWidth = 1;
  for (const km of [100, 200, 300, 400]) {
    const pts = [];
    for (let a = 0; a <= 360; a += 6) pts.push(spot(km, a));
    c.beginPath(); m.path(c, pts); c.stroke();
    const [x, y] = m.xy(...spot(km, 0));
    c.fillStyle = "#6C82A0"; c.fillText(km + " km", x + 4, y - 4);
  }
  c.setLineDash([]);
  if (outline && reach && reach.best) {
    c.strokeStyle = "rgba(231,225,211,0.55)"; c.lineWidth = 1.5; c.beginPath();
    let run = [];
    const end = () => { if (run.length) m.path(c, run); run = []; };
    reach.far.forEach((f, i) => { if (f) run.push(spot(f, i * 10), spot(f, i * 10 + 5), spot(f, i * 10 + 10)); else end(); });
    if (reach.far[0] && reach.far[35]) run.push(spot(reach.far[0], 0));
    end(); c.stroke();
  }
  if (trails) for (const [hex, t] of Object.entries(detail.trails)) {
    if (t.length < 2) continue;
    c.beginPath(); m.path(c, t.map((p) => [p.lat, p.lon]));
    c.strokeStyle = hex === pick ? "#FFB44C" : "rgba(79,209,197,0.4)"; c.lineWidth = hex === pick ? 2.5 : 1.5; c.stroke();
  }
  for (const a of S.aircraft) {
    if (a.lat == null) continue;
    const [x, y] = m.xy(a.lat, a.lon), me = a.hex === pick, color = a.emergency ? "#F06464" : me ? "#FFB44C" : "#4FD1C5";
    plane(c, x, y, a.track_deg, color, me ? 1.25 : 1, a.category === "A7");
    if (a.emergency) { c.strokeStyle = "#F06464"; c.lineWidth = 2; c.beginPath(); c.arc(x, y, 16, 0, 7); c.stroke(); }
    if (labels || me) { m.text(c, name(a), x + 13, y - 1); if (m.k > 60 || me) m.text(c, height(a) + climb(a), x + 13, y + 12, "#A9B8CC"); }
    m.hits.push({ x, y, hex: a.hex, label: `${name(a)}, ${height(a)} ft, ${num(a.speed_kt)} kt` });
  }
  drawStation(c, m, st);
}
const ORDER = { dist: (a, b) => (a.dist_km || 1e9) - (b.dist_km || 1e9), alt: (a, b) => (b.alt_ft || 0) - (a.alt_ft || 0), speed: (a, b) => (b.speed_kt || 0) - (a.speed_kt || 0), name: (a, b) => name(a).localeCompare(name(b)) };

function drawList() {
  if (S.view !== "aircraft" || !map) return;
  const list = [...S.aircraft].sort((a, b) => (b.emergency ? 1 : 0) - (a.emergency ? 1 : 0) || ORDER[sort](a, b));
  const on1090 = S.status && S.status.radio.mode === "adsb";
  fill(info, tag(on1090 ? "live" : "none", on1090 ? "Listening on 1090 MHz" : "Receiver is on another mode"), h("span", { class: "muted" }, " " + list.length + " aircraft now"));
  const th = (id, text, cls) => h("th", { class: cls, "aria-sort": sort === id ? "ascending" : null }, h("button", { type: "button", class: "th-btn", onclick: () => { sort = id; drawList(); } }, text, sort === id ? " ▾" : ""));
  fill(body, h("thead", null, h("tr", null, th("name", "Flight"), th("alt", "Height ft", "num"), th("speed", "Speed kt", "num"), th("dist", "Distance", "num"), h("th", null, "Squawk"))),
    h("tbody", null, list.length ? list.slice(0, 80).map((a) => h("tr", { class: "click-row" + (a.emergency ? " emerg-row" : "") + (a.hex === pick ? " picked" : ""), onclick: () => choose(a.hex) },
      h("td", { class: "call-cell" }, h("button", { type: "button", class: "row-btn" }, name(a))), h("td", { class: "num" }, height(a) + climb(a)), h("td", { class: "num" }, num(a.speed_kt)), h("td", { class: "num" }, a.dist_km ? num(a.dist_km) + " km " + compass(a.bearing_deg) : "–"),
      h("td", null, a.squawk || "–", SQUAWK[a.squawk] ? " " + SQUAWK[a.squawk] : ""))) : h("tr", null, h("td", { colspan: 5 }, "No aircraft right now. ADS-B is one step of the patrol; choose it in Settings to stay on it."))));
  card();
  map.redraw();
}
function card() {
  const a = S.aircraft.find((q) => q.hex === pick);
  if (!a) { fill(side, h("p", { class: "muted" }, pick ? "This aircraft is out of range now." : "Choose an aircraft on the map or in the list.")); return; }
  const msgs = S.signals.filter((e) => e.mode === "acars" && a.flight && e.flight && e.flight.replace(/\W/g, "").slice(-4) === a.flight.replace(/\W/g, "").slice(-4)).slice(0, 3);
  const row = (k, v) => v && h("div", { class: "kv" }, h("dt", null, k), h("dd", null, v));
  fill(side, h("div", { class: "card-title" }, name(a), a.emergency && tag("bad", SQUAWK[a.squawk] || "Emergency")),
    h("dl", { class: "kvs" }, row("Address", a.hex.toUpperCase()), row("Type", CAT[a.category]), row("Height", height(a) + (a.on_ground ? "" : " ft")), row("Cleared to", a.nav_alt_ft ? a.nav_alt_ft.toLocaleString("en-GB") + " ft" : ""),
      row("Climb", Math.abs(a.climb_fpm || 0) >= 100 ? (a.climb_fpm > 0 ? "+" : "") + a.climb_fpm + " ft/min" : "level"), row("Speed", num(a.speed_kt) + " kt (" + num(a.speed_kt * 1.852) + " km/h)"), row("Mach", a.mach ? a.mach.toFixed(2) : ""),
      row("Heading", num(a.track_deg) + "° " + compass(a.track_deg || 0)), row("Distance", a.dist_km ? num(a.dist_km, 1) + " km, " + num(a.bearing_deg) + "° " + compass(a.bearing_deg) : ""),
      row("Look up", a.dist_km ? num(Math.atan2(a.alt_ft * 0.0003048 - a.dist_km * a.dist_km / 12742, a.dist_km) * 57.2958, 1) + "° above the horizon" : ""),
      row("Wind there", a.wind_kt ? num(a.wind_kt) + " kt from " + num(a.wind_dir) + "°" : ""), row("Outside air", a.oat_c != null ? num(a.oat_c) + " °C" : ""), row("Signal", num(a.rssi, 1) + " dB, " + a.messages + " messages")),
    msgs.length > 0 && h("div", { class: "muted" }, "Possible ACARS from this flight:", msgs.map((e) => h("div", { class: "msg-line" }, e.plain || e.message || e.label))),
    h("div", { class: "btn-row" }, h("button", { type: "button", class: "btn btn-small", onclick: () => { if (a.lat != null) map.center(a.lat, a.lon); } }, "Centre map"), link("https://globe.adsbexchange.com/?icao=" + encodeURIComponent(a.hex), "Look up online")));
}
function choose(hex) { pick = pick === hex ? null : hex; drawList(); }

async function loadDetail(force) {
  if (!force && Date.now() - last < 4000) return;
  last = Date.now();
  try { detail = await api("/api/air"); } catch (_) { return; }
  fill(seen, detail.seen.length ? h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Flight"), h("th", null, "First"), h("th", null, "Last"), h("th", { class: "num" }, "Highest ft"), h("th", { class: "num" }, "Nearest"))),
    h("tbody", null, detail.seen.slice(0, 60).map((a) => h("tr", null, h("td", { class: "call-cell" }, a.flight || a.hex.toUpperCase()), h("td", { class: "time-cell" }, hm(a.first)), h("td", { class: "time-cell" }, hm(a.last)), h("td", { class: "num" }, a.max_alt ? a.max_alt.toLocaleString("en-GB") : "–"), h("td", { class: "num" }, a.min_dist ? num(a.min_dist) + " km" : "–"))))) : h("p", { class: "muted" }, "Nothing yet today."));
  map.redraw();
}
const WORD = { good: "Good", fair: "Could be better", warn: "Check this", none: "Note" };
const day = (d) => new Date(d + "T12:00:00Z").toLocaleDateString("en-GB", { day: "numeric", month: "short", timeZone: "UTC" });
function drawRange() {
  if (S.view !== "aircraft" || !range || !reach) return;
  const r = reach;
  if (!r.best) { fill(range, h("p", { class: "muted" }, days === 1 ? "No aircraft with a position today." : "Fills up as aircraft are heard.")); return; }
  const deg = (v) => v == null ? "–" : num(Math.max(0, v)) + "°", lv = r.levels, last = lv.length && lv[lv.length - 1].km;
  const step = [5, 10, 20, 50, 100].find((q) => last / q <= 7) || 100, low = lv.length && Math.floor(Math.min(-30, ...lv.map((v) => v.db)) / 10) * 10, tall = Math.max(50, Math.ceil(Math.max(...r.days.map((d) => d.best)) / 50) * 50);
  fill(range, h("div", { class: "range-grid" },
    h("div", null, rangeChart(r, "Where aircraft were received around the station, by direction and distance")),
    h("div", null, h("div", { class: "stats" }, stat("Farthest", num(r.best) + " km", [r.best_flight, r.best_at && stamp(r.best_at)].filter(Boolean).join(", ")), stat("9 of 10 within", r.typical ? num(r.typical) + " km" : "–"),
      stat("Lowest", deg(r.low), "above the horizon"), stat("Positions", r.positions.toLocaleString("en-GB"), "since " + day(r.since))),
      r.findings.length > 0 && h("ul", { class: "findings" }, r.findings.map((f) => h("li", null, tag(f.kind, WORD[f.kind]), h("p", null, f.text)))),
      h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Direction"), h("th", { class: "num" }, "Farthest"), h("th", { class: "num" }, "9 of 10"), h("th", { class: "num" }, "Lowest"), h("th", { class: "num" }, "Positions"))),
        h("tbody", null, r.directions.map((d) => h("tr", null, h("td", { class: "call-cell" }, d.name), h("td", { class: "num" }, d.far ? num(d.far) + " km" : "–"), h("td", { class: "num" }, d.typical ? num(d.typical) + " km" : "–"), h("td", { class: "num" }, deg(d.low)), h("td", { class: "num" }, d.positions.toLocaleString("en-GB"))))))))),
  h("div", { class: "range-more" },
    lv.length > 2 && h("div", null, h("h3", null, "Signal by distance"), lineChart({ series: [{ name: "Average", color: "#4FD1C5", pts: lv.map((v) => [v.km, v.db]) }], x0: 0, x1: last * 1.03, y0: low, y1: 0, share: 0.49, height: 190,
      xTicks: Array.from({ length: Math.floor(last / step) + 1 }, (_, i) => i * step), yTicks: Array.from({ length: -low / 10 + 1 }, (_, i) => low + i * 10), fmtX: (v, full) => full ? "About " + num(v) + " km" : v ? v + " km" : "0", fmtY: (v, full) => full ? num(v, 1) + " dB" : v + "", label: "Average signal level in dB by distance" })),
    r.days.length > 2 && h("div", null, h("h3", null, "Farthest per day"), barChart({ data: r.days.map((d) => ({ v: d.best, color: "#4FD1C5", x: r.days.length < 9 || d === r.days[0] || d === r.days[r.days.length - 1] ? day(d.day) : "", tip: [day(d.day), num(d.best) + " km", num(d.positions) + " positions"] })), max: tall, yTicks: [0, tall / 2, tall], label: "Farthest position in km on each day", height: 190 }))));
  map.redraw();
}
async function loadRange() {
  try { reach = await api("/api/range?days=" + days); } catch (_) { return; }
  drawRange();
}
export const aircraft = {
  id: "aircraft", label: "Aircraft",
  build(root) {
    const st = station();
    map = new GeoMap({ lat: st.lat, lon: st.lon, span: 9, label: "Map of aircraft", draw: drawAir, pick: (hit) => { pick = hit ? hit.hex : null; drawList(); } });
    info = h("span"); body = h("table", { class: "data-table compact" }); side = h("div"); seen = h("div", { class: "scroll-box" }); range = h("div");
    const box = (text, val, set) => h("label", { class: "toggle-chip" }, h("input", { type: "checkbox", checked: val, onchange: (e) => { set(e.target.checked); map.redraw(); } }), text);
    add(root, [head("Aircraft", null, info, box("Trails", trails, (v) => { trails = v; }), box("Names", labels, (v) => { labels = v; }), box("Range", outline, (v) => { outline = v; }), h("a", { class: "btn btn-small", href: "/api/export/aircraft.csv" }, "Download today")),
      h("div", { class: "map-side" }, h("div", { class: "panel map-panel tall" }, map.node), h("div", null, panel("Selected", null, side), h("div", { class: "table-wrap scroll-tall" }, body))),
      panel("Reception range", chips(() => [[1, "Today"], [7, "7 days"], [30, "30 days"]], () => days, (v) => { days = v; loadRange(); }, "Period"), range), createFR24Summary(), panel("Heard today", null, seen)]);
  },
  show() { drawList(); loadDetail(true); loadRange(); refreshFR24(); },
  tick(n) { if (n % 5 === 0) loadDetail(); if (n % 60 === 0) loadRange(); }
};
const warned = new Set();
on("aircraft", () => {
  for (const a of S.aircraft) if (a.emergency && !warned.has(a.hex)) { warned.add(a.hex); toast(`${name(a)} sends squawk ${a.squawk}: ${SQUAWK[a.squawk] || "emergency"}`, true); }
  drawList();
});
on("data", drawList); on("radio", drawList); on("timemode", () => { if (S.view === "aircraft") { loadDetail(true); drawRange(); } });

/* ---------- ACARS ---------- */
// The station joins the parts of each message and puts it into plain words (/api/acars).
const KINDS = [["main", "Messages"], ["position", "Positions"], ["weather", "Weather"], ["fault", "Faults"], ["request", "Requests"], ["text", "Texts"], ["link", "Radio link"], ["all", "All"]];
let abody, amap, aq = "", kind = "main", ainfo, msgs = null, wait;
const opened = new Set();
const inKind = (m) => kind === "all" || (kind === "main" ? m.kind !== "link" && (m.raw || m.kind !== "other") : kind === "text" ? m.kind === "text" || m.kind === "control" : m.kind === kind);
const words = (m) => [m.flight, m.airline, m.tail, m.label, m.title, m.text, m.route, m.from, m.to, m.raw, (m.facts || []).map((f) => f.value).join(" ")].join(" ").toLowerCase();

function original(m) {
  const note = [m.parts > 1 && m.parts + " parts", "label " + m.label, m.freq_mhz && m.freq_mhz.toFixed(3) + " MHz", m.snr != null && num(m.snr) + " dB", m.repeats > 1 && "sent " + m.repeats + " times", m.errors && m.errors + " characters repaired"].filter(Boolean).join(", ");
  if (!m.raw) return h("p", { class: "muted acars-foot" }, "No text, " + note);
  return h("details", { class: "acars-foot", open: opened.has(m.id), ontoggle: (e) => { if (e.target.open) opened.add(m.id); else opened.delete(m.id); } },
    h("summary", null, "Original message", h("span", { class: "muted" }, " " + note)), h("pre", { class: "acars-text" }, m.raw));
}
function message(m) {
  return h("article", { class: "acars" },
    h("div", { class: "acars-head" }, h("span", { class: "time-cell" }, stamp(m.time)), h("strong", null, m.flight || "No flight number"), h("span", { class: "muted" }, [m.airline, m.tail].filter(Boolean).join(", ")), m.route && h("span", { class: "muted push" }, m.route)),
    h("h2", { class: "acars-title" }, m.title), m.text && h("p", { class: "acars-plain" }, m.text),
    m.facts && h("dl", { class: "acars-facts" }, m.facts.map((f) => [h("dt", null, f.name), h("dd", null, f.value)])),
    m.note && h("p", { class: "muted" }, m.note), original(m));
}
function drawAcars() {
  if (S.view !== "acars" || !abody || !msgs) return;
  const list = msgs.filter((m) => inKind(m) && (!aq || words(m).includes(aq)));
  const count = (f) => new Set(msgs.map(f).filter(Boolean)).size;
  fill(ainfo, stat("Messages", msgs.length), stat("Flights", count((m) => m.flight)), stat("Aircraft", count((m) => m.tail)), stat("With a position", msgs.filter((m) => m.lat != null).length));
  fill(abody, list.length ? list.slice(0, 120).map(message) : empty(msgs.length ? "No message fits these filters." : "No ACARS messages yet. The patrol listens on VHF airline channels; most text comes from aircraft near busy airports."));
  amap.redraw();
}
async function loadAcars() {
  clearTimeout(wait); wait = 0;
  if (S.view !== "acars") return;
  try { msgs = await api("/api/acars"); } catch (e) { if (!msgs) fill(abody, empty("The messages could not be loaded: " + e.message)); return; }
  drawAcars();
}
export const acars = {
  id: "acars", label: "ACARS",
  build(root) {
    const st = station();
    abody = h("div", { class: "acars-list" }); ainfo = h("div", { class: "stats" });
    amap = new GeoMap({ lat: st.lat, lon: st.lon, span: 14, label: "Map of positions in ACARS messages", draw(c, map) {
      const done = new Set();
      for (const e of msgs || []) {
        if (e.lat == null) continue;
        const key = e.flight || e.tail || e.id;
        const [x, y] = map.xy(e.lat, e.lon);
        c.fillStyle = done.has(key) ? "rgba(196,155,255,0.45)" : "#C49BFF";
        c.beginPath(); c.arc(x, y, done.has(key) ? 3 : 5, 0, 7); c.fill();
        if (!done.has(key)) map.text(c, key, x + 8, y + 4);
        done.add(key);
        map.hits.push({ x, y, label: key + ", " + stamp(e.time) });
      }
      drawStation(c, map, station());
    } });
    add(root, [head("ACARS", "Messages between airliners and the ground, on VHF, put into plain words.",
      h("input", { type: "search", placeholder: "Search messages", "aria-label": "Search ACARS", oninput: (e) => { aq = e.target.value.trim().toLowerCase(); drawAcars(); } }),
      chips(() => KINDS, () => kind, (v) => { kind = v; drawAcars(); }, "Kind"),
      h("a", { class: "btn btn-small", href: "/api/export/signals.csv?mode=acars" }, "Download CSV")),
    ainfo, h("div", { class: "map-side" }, abody, h("div", { class: "panel map-panel" }, amap.node))]);
  },
  show() { drawAcars(); loadAcars(); }
};
// Long messages arrive as many parts within seconds, so new ones are fetched together.
on("signal", (e) => { if (e.mode === "acars" && !wait) wait = setTimeout(loadAcars, 1500); }); on("data", loadAcars); on("timemode", drawAcars);
