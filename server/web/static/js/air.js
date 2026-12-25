// Aircraft (ADS-B) and airline messages (ACARS).
import { S, h, fill, add, on, api, post, head, panel, chips, action, stat, tag, empty, hms, hm, stamp, num, ago, station, distBearing, compass, toast, link } from "./core.js";
import { GeoMap, drawStation } from "./map.js";
import { rangePlot } from "./charts.js";
import { where } from "./live.js";

const SQUAWK = { 7500: "Unlawful interference", 7600: "Radio failure", 7700: "Emergency" };
const CAT = { A1: "Light aircraft", A2: "Small aircraft", A3: "Large aircraft", A4: "High-vortex large", A5: "Heavy aircraft", A6: "High performance", A7: "Helicopter", B1: "Glider", B2: "Balloon", B4: "Ultralight", B6: "Drone", C1: "Emergency vehicle", C2: "Service vehicle" };

let map, body, info, side, seen, range, detail = { trails: {}, seen: [], coverage: { sectors: [] } }, pick = null, sort = "dist", trails = true, labels = true, last = 0;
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
  const st = station();
  c.setLineDash([3, 4]); c.strokeStyle = "#33486A"; c.lineWidth = 1;
  for (const km of [100, 200, 300, 400]) {
    const k = 180 / Math.PI / 6371 * km, pts = [];
    for (let a = 0; a <= 360; a += 6) { const r = a * Math.PI / 180; pts.push([st.lat + k * Math.cos(r), st.lon + k * Math.sin(r) / Math.cos((st.lat + k * Math.cos(r) / 2) * Math.PI / 180)]); }
    c.beginPath(); m.path(c, pts); c.stroke();
    const [x, y] = m.xy(st.lat + k, st.lon);
    c.fillStyle = "#6C82A0"; c.fillText(km + " km", x + 4, y - 4);
  }
  c.setLineDash([]);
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
    msgs.length > 0 && h("div", { class: "muted" }, "Possible ACARS from this flight:", msgs.map((e) => h("div", { class: "msg-line" }, e.message || e.label))),
    h("div", { class: "btn-row" }, h("button", { type: "button", class: "btn btn-small", onclick: () => { if (a.lat != null) map.center(a.lat, a.lon); } }, "Centre map"), link("https://globe.adsbexchange.com/?icao=" + encodeURIComponent(a.hex), "Look up online")));
}
function choose(hex) { pick = pick === hex ? null : hex; drawList(); }

async function loadDetail(force) {
  if (!force && Date.now() - last < 4000) return;
  last = Date.now();
  try { detail = await api("/api/air"); } catch (_) { return; }
  const c = detail.coverage;
  fill(range, c.best ? [rangePlot(c.sectors, "Farthest aircraft in each direction"), h("p", { class: "muted" }, `Record: ${num(c.best)} km (${c.best_flight || "unknown"}, ${stamp(c.best_at)}). Counting since ${stamp(c.since)}.`),
    S.authed && action("Start again", "Resetting…", async () => { await post("/api/air/reset-range"); await loadDetail(true); toast("Range record cleared"); })] : h("p", { class: "muted" }, "Fills up as aircraft are heard."));
  fill(seen, detail.seen.length ? h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Flight"), h("th", null, "First"), h("th", null, "Last"), h("th", { class: "num" }, "Highest ft"), h("th", { class: "num" }, "Nearest"))),
    h("tbody", null, detail.seen.slice(0, 60).map((a) => h("tr", null, h("td", { class: "call-cell" }, a.flight || a.hex.toUpperCase()), h("td", { class: "time-cell" }, hm(a.first)), h("td", { class: "time-cell" }, hm(a.last)), h("td", { class: "num" }, a.max_alt ? a.max_alt.toLocaleString("en-GB") : "–"), h("td", { class: "num" }, a.min_dist ? num(a.min_dist) + " km" : "–"))))) : h("p", { class: "muted" }, "Nothing yet today."));
  map.redraw();
}
export const aircraft = {
  id: "aircraft", label: "Aircraft",
  build(root) {
    const st = station();
    map = new GeoMap({ lat: st.lat, lon: st.lon, span: 9, label: "Map of aircraft", draw: drawAir, pick: (hit) => { pick = hit ? hit.hex : null; drawList(); } });
    info = h("span"); body = h("table", { class: "data-table compact" }); side = h("div"); seen = h("div", { class: "scroll-box" }); range = h("div", { class: "center" });
    const box = (text, val, set) => h("label", { class: "toggle-chip" }, h("input", { type: "checkbox", checked: val, onchange: (e) => { set(e.target.checked); map.redraw(); } }), text);
    add(root, [head("Aircraft", null, info, box("Trails", trails, (v) => { trails = v; }), box("Names", labels, (v) => { labels = v; }), h("a", { class: "btn btn-small", href: "/api/export/aircraft.csv" }, "Download today")),
      h("div", { class: "map-side" }, h("div", { class: "panel map-panel tall" }, map.node), h("div", null, panel("Selected", null, side), h("div", { class: "table-wrap scroll-tall" }, body))),
      h("div", { class: "two" }, panel("Heard today", null, seen), panel("Reception range", null, range))]);
  },
  show() { drawList(); loadDetail(true); },
  tick(n) { if (n % 5 === 0) loadDetail(); }
};
const warned = new Set();
on("aircraft", () => {
  for (const a of S.aircraft) if (a.emergency && !warned.has(a.hex)) { warned.add(a.hex); toast(`${name(a)} sends squawk ${a.squawk}: ${SQUAWK[a.squawk] || "emergency"}`, true); }
  drawList();
});
on("data", drawList); on("radio", drawList); on("timemode", () => S.view === "aircraft" && loadDetail(true));

/* ---------- ACARS ---------- */
const LABELS = { H1: "Aircraft system or terminal message", "5Z": "Airline message", SA: "Media advisory", Q0: "Link test", QA: "Out of the gate", QB: "Took off", QC: "Landed", QD: "At the gate", QE: "Out of the gate", QF: "Took off", QG: "Out and returned", QH: "Out of the gate", SQ: "Ground station ident", "5U": "Weather request", "5D": "ATIS request", "5R": "Position report", C1: "To the cockpit printer", RA: "Command or answer", A6: "Tracking request (ADS-C)", B6: "Tracking report (ADS-C)", AA: "Controller message (CPDLC)", BA: "Pilot message (CPDLC)", B1: "Oceanic clearance request", B3: "Departure clearance request", A3: "Departure clearance", B9: "ATIS request", A9: "ATIS report", 52: "Time request", 54: "Voice contact request" };
export function labelText(l) {
  if (!l) return "";
  if (l === "_d" || l === "_\x7f" || l === "_") return "Acknowledgement";
  return LABELS[l] || "";
}
let abody, amap, aq = "", kind = "all", ainfo;
const EMPTYISH = (e) => !e.message || /^_/.test(e.label || "");
function drawAcars() {
  if (S.view !== "acars" || !abody) return;
  const all = S.signals.filter((e) => e.mode === "acars");
  const list = all.filter((e) => (kind === "all" || (kind === "text" ? !EMPTYISH(e) : kind === "pos" ? e.lat != null : e.interesting)) && (!aq || [e.flight, e.tail, e.message, e.label, e.meta && Object.values(e.meta).join(" ")].join(" ").toLowerCase().includes(aq)));
  const flights = new Set(all.map((e) => e.flight).filter(Boolean)), planes = new Set(all.map((e) => e.tail).filter(Boolean));
  fill(ainfo, stat("Messages", all.length), stat("Flights", flights.size), stat("Aircraft", planes.size), stat("With a position", all.filter((e) => e.lat != null).length));
  fill(abody, list.length ? list.slice(0, 120).map((e) => {
    const m = e.meta || {}, route = m.from || m.to ? (m.from || "?") + " → " + (m.to || "?") : "";
    const times = [["Expected", m.eta], ["Off gate", m.gate_out], ["Took off", m.wheels_off], ["Landed", m.wheels_on], ["At gate", m.gate_in]].filter((t) => t[1]).map((t) => t[0] + " " + t[1]).join(", ");
    return h("article", { class: "acars" + (e.interesting ? " acars-good" : "") },
      h("div", { class: "acars-head" }, h("span", { class: "time-cell" }, stamp(e.timestamp)), h("strong", null, e.flight || "No flight number"), e.tail && h("span", null, e.tail), route && h("span", { class: "route" }, route), h("span", { class: "muted" }, [e.label, labelText(e.label)].filter(Boolean).join(" · ")), h("span", { class: "muted push" }, (e.freq_mhz ? e.freq_mhz.toFixed(3) + " MHz" : "") + (e.snr != null ? "  " + num(e.snr) + " dB" : ""))),
      e.message ? h("pre", { class: "acars-text" }, e.message) : h("div", { class: "muted" }, "No text"),
      (times || e.lat != null || m.errors) && h("div", { class: "muted" }, [times, e.lat != null && "Position " + e.lat.toFixed(2) + ", " + e.lon.toFixed(2) + " (" + where(e) + ")", m.errors && m.errors + " characters repaired"].filter(Boolean).join(" · ")),
      m.decoded && h("details", null, h("summary", null, "Decoded content"), h("pre", { class: "acars-text" }, m.decoded)));
  }) : empty(all.length ? "No message fits these filters." : "No ACARS messages yet. The patrol listens on VHF airline channels; most text comes from aircraft near busy airports."));
  amap.redraw();
}
export const acars = {
  id: "acars", label: "ACARS",
  build(root) {
    const st = station();
    abody = h("div", { class: "acars-list" }); ainfo = h("div", { class: "stats" });
    amap = new GeoMap({ lat: st.lat, lon: st.lon, span: 14, label: "Map of positions in ACARS messages", draw(c, m) {
      const done = new Set();
      for (const e of S.signals) {
        if (e.mode !== "acars" || e.lat == null) continue;
        const key = e.flight || e.tail || e.id;
        const [x, y] = m.xy(e.lat, e.lon);
        c.fillStyle = done.has(key) ? "rgba(196,155,255,0.45)" : "#C49BFF";
        c.beginPath(); c.arc(x, y, done.has(key) ? 3 : 5, 0, 7); c.fill();
        if (!done.has(key)) m.text(c, key, x + 8, y + 4);
        done.add(key);
        m.hits.push({ x, y, label: key + ", " + stamp(e.timestamp) });
      }
      drawStation(c, m, station());
    } });
    add(root, [head("ACARS", "Short text messages between airliners and the ground, on VHF.",
      h("input", { type: "search", placeholder: "Search flight, tail or text", "aria-label": "Search ACARS", oninput: (e) => { aq = e.target.value.trim().toLowerCase(); drawAcars(); } }),
      chips(() => [["all", "All"], ["text", "With text"], ["pos", "With position"], ["good", "Highlights"]], () => kind, (v) => { kind = v; drawAcars(); }, "Kind"),
      h("a", { class: "btn btn-small", href: "/api/export/signals.csv?mode=acars" }, "Download CSV")),
    ainfo, h("div", { class: "map-side" }, abody, h("div", { class: "panel map-panel" }, amap.node))]);
  },
  show: drawAcars
};
on("signal", (e) => e.mode === "acars" && drawAcars()); on("data", drawAcars); on("timemode", drawAcars);
