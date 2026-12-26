// Sun, moon and sky events; space weather and shortwave conditions.
import { S, h, fill, add, on, api, post, head, panel, chips, action, stat, tag, empty, hm, day, dayYear, stamp, num, now, span, ago, station, compass, distBearing } from "./core.js";
import { GeoMap, drawStation } from "./map.js";
import { lineChart, barChart, moonFace, skyPlot } from "./charts.js";

let sky = null, box, kind = "all", loaded = 0;
export async function loadSky() { sky = await api("/api/sky"); loaded = Date.now(); return sky; }
const SEEN = { yes: ["good", "Visible from here"], partly: ["fair", "Partly visible from here"], no: ["none", "Not visible from here"] };
const GROUP = { phase: "Moon", moon: "Moon", season: "Seasons", shower: "Meteors", solar: "Eclipses", lunar: "Eclipses" };

function drawSky() {
  if (S.view !== "sky" || !box || !sky) return;
  const d = sky.day, s = sky.sun, m = sky.moon, ph = sky.phase, up = (a) => a.alt > -0.83;
  const state = s.alt > -0.83 ? "Day" : s.alt > -6 ? "Civil twilight" : s.alt > -12 ? "Nautical twilight" : s.alt > -18 ? "Astronomical twilight" : "Night";
  const kv = (rows) => h("dl", { class: "kvs" }, rows.map(([k, v]) => h("div", { class: "kv" }, h("dt", null, k), h("dd", null, v || "Not today"))));
  const t = (v) => v ? hm(v) : null;
  const start = new Date(sky.day_start) / 1000, ticks = [0, 3, 6, 9, 12, 15, 18, 21, 24].map((x) => start + x * 3600);
  const visible = S.upcoming.filter((p) => p.visible && new Date(p.los) > now()).slice(0, 6);
  const events = sky.events.filter((e) => kind === "all" || GROUP[e.kind] === kind);
  const dayLen = d.sunrise && d.sunset ? (new Date(d.sunset) - new Date(d.sunrise)) / 1000 : 0;
  fill(box,
    h("div", { class: "three" },
      panel("Sun", tag(up(s) ? "live" : "none", state), h("div", { class: "big-count" }, up(s) ? num(s.alt) + "° up, " + compass(s.az) : num(-s.alt) + "° below"), kv([["Rises", t(d.sunrise)], ["Highest", t(d.noon)], ["Sets", t(d.sunset)], ["Daylight", dayLen > 0 && span(dayLen)], ["Dark sky", d.astro_dusk && d.astro_dawn ? "until " + t(d.astro_dawn) + " and from " + t(d.astro_dusk) : "none"]])),
      panel("Moon", tag(up(m) ? "live" : "none", up(m) ? "Up" : "Down"), h("div", { class: "moon-row" }, moonFace(ph.illuminated, ph.angle), h("div", null, h("div", { class: "card-title" }, ph.name), h("div", { class: "muted" }, num(ph.illuminated * 100) + "% lit"))), kv([["Rises", t(d.moonrise)], ["Sets", t(d.moonset)], ["Now", up(m) ? num(m.alt) + "° up, " + compass(m.az) : "below the horizon"], ["Distance", Math.round(ph.dist_km).toLocaleString("en-GB") + " km"]])),
      panel("Where to look", null, h("div", { class: "center" }, skyPlot([], [{ az: s.az, el: s.alt, name: "Sun", color: "#D0851C", r: 7 }, { az: m.az, el: m.alt, name: "Moon", color: "#5B8DEF", r: 6 }], "Sun and moon in the sky now")), !up(s) && !up(m) && h("p", { class: "muted center" }, "Both are below the horizon"))),
    panel("Height above the horizon today", null, lineChart({
      series: [{ name: "Sun", color: "#D0851C", pts: sky.curve.map((c) => [c.t, c.sun]) }, { name: "Moon", color: "#5B8DEF", pts: sky.curve.map((c) => [c.t, c.moon]) }],
      x0: start, x1: start + 86400, y0: -90, y1: 90, base: 0, xTicks: ticks, yTicks: [-60, -30, 0, 30, 60], fmtX: (v) => hm(v * 1000), fmtY: (v, long) => (long ? num(v) : v) + "°", marks: [{ x: now() / 1000, text: "now" }], label: "Sun and moon height through today"
    })),
    visible.length > 0 && panel("Space stations you can see without a telescope", null, h("p", { class: "muted" }, "The space stations, when they are in sunlight and your sky is dark. Look for a bright, steady, moving point."), h("div", { class: "line-list" }, visible.map((p) => h("div", { class: "line" }, h("strong", null, p.satellite), h("span", null, stamp(p.aos) + " to " + hm(p.los)), h("span", null, compass(p.az_aos) + " → " + compass(p.az_los) + ", " + num(p.max_elevation) + "° high"))))),
    panel("The coming year", chips(() => [["all", "All"], ["Moon", "Moon"], ["Meteors", "Meteors"], ["Eclipses", "Eclipses"], ["Seasons", "Seasons"]], () => kind, (v) => { kind = v; drawSky(); }, "Kind of event"),
      h("div", { class: "events" }, events.slice(0, kind === "all" ? 40 : 80).map((e) => h("div", { class: "event" }, h("div", { class: "event-date" }, h("strong", null, dayYear(e.t)), h("span", null, hm(e.t))), h("div", null, h("strong", null, e.title), h("div", { class: "muted" }, e.detail), e.start && e.end && h("div", { class: "muted small" }, hm(e.start) + " to " + hm(e.end))), h("div", null, SEEN[e.seen] && tag(...SEEN[e.seen])), h("div", { class: "muted small" }, new Date(e.t) > now() ? "in " + span((new Date(e.t) - now()) / 1000).replace(/ \d\d s$/, "") : "now"))))));
}
export const skyView = {
  id: "sky", label: "Sky",
  build(root) { box = h("div"); add(root, [head("Sky", "Sun, moon, eclipses and meteor showers, worked out for this station."), box]); },
  async show() { try { await loadSky(); drawSky(); } catch (e) { fill(box, empty(e.message)); } },
  tick(n) { if (Date.now() - loaded > 60000) { loaded = Date.now(); loadSky().then(drawSky).catch(() => { }); } }
};
on("timemode", drawSky);

/* ---------- shortwave ---------- */
// The NCDXF/IARU beacons take turns: 18 stations, ten seconds each, on five bands.
export const BEACONS = [["4U1UN", "New York", 40.75, -73.97], ["VE8AT", "Arctic Canada", 79.99, -85.95], ["W6WX", "California", 37.16, -121.9], ["KH6RS", "Hawaii", 20.77, -156.45], ["ZL6B", "New Zealand", -41.06, 175.58], ["VK6RBP", "Western Australia", -32.11, 116.03], ["JA2IGY", "Japan", 34.45, 136.78], ["RR9O", "Siberia", 54.98, 82.89], ["VR2B", "Hong Kong", 22.27, 114.15],
  ["4S7B", "Sri Lanka", 6.9, 79.87], ["ZS6DN", "South Africa", -25.9, 28.3], ["5Z4B", "Kenya", -1.25, 36.77], ["4X6TU", "Israel", 32.05, 34.78], ["OH2B", "Finland", 60.3, 24.7], ["CS3B", "Madeira", 32.72, -16.8], ["LU4AA", "Argentina", -34.6, -58.4], ["OA4B", "Peru", -12.07, -76.95], ["YV5B", "Venezuela", 9.08, -67.5]];
const BANDS = [14.1, 18.11, 21.15, 24.93, 28.2];
export const beaconAt = (band, ms) => (Math.floor(ms / 10000) - band + 18000) % 18;

let wx = null, propData = null, hbox, pbox, bnow, hmap, sunAt = null, slot = -1;
const G = ["", "G1 minor", "G2 moderate", "G3 strong", "G4 severe", "G5 extreme"];
const kpState = (k) => k >= 5 ? ["bad", "Storm"] : k >= 4 ? ["warn", "Unsettled"] : ["good", "Quiet"];
const GRADE = { good: ["good", "Good"], fair: ["fair", "Fair"], poor: ["warn", "Poor"], closed: ["bad", "Closed"] };

function drawBeacons() {
  if (!bnow) return;
  const st = station(), left = 10 - Math.floor(now() / 1000) % 10;
  fill(bnow, h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "MHz"), h("th", null, "Sending now"), h("th", null, "From"), h("th", { class: "num" }, "Distance"), h("th", null, `Next in ${left} s`))),
    h("tbody", null, BANDS.map((f, i) => { const b = BEACONS[beaconAt(i, now())], n = BEACONS[beaconAt(i, now() + 10000)], d = distBearing(st.lat, st.lon, b[2], b[3]); return h("tr", null, h("td", { class: "call-cell" }, f.toFixed(3)), h("td", { class: "call-cell" }, b[0]), h("td", null, b[1]), h("td", { class: "num" }, Math.round(d.km).toLocaleString("en-GB") + " km " + compass(d.deg)), h("td", { class: "muted" }, n[0])); }))));
}
function drawHF() {
  if (S.view !== "hf" || !hbox || !wx) return;
  if (!wx.updated) { fill(hbox, empty(wx.error || "Space weather has not been downloaded yet. It needs the internet and a correct date.")); return; }
  const kp = wx.kp.slice(-44), scale = (l, x) => x && (x.level > 0 ? tag(x.level >= 3 ? "bad" : "warn", `${l}${x.level} ${x.text}`) : tag("good", l + "0 none"));
  let lastDay = "";
  fill(hbox,
    h("div", { class: "summary-line" }, tag(...kpState(wx.kp_now)), h("strong", null, wx.summary)),
    h("div", { class: "stats" }, stat("Kp now", num(wx.kp_now, 1), "0 calm, 9 extreme"), stat("Solar flux", num(wx.sfi), "over 120 helps the high bands"), stat("A index", num(wx.a_index), "under 10 is calm"), stat("Solar wind", num(wx.wind_km_s) + " km/s", "300 to 500 is usual"), stat("Field Bz", (wx.bz_nt > 0 ? "+" : "") + num(wx.bz_nt, 1) + " nT", "strongly negative stirs storms"), stat("X-ray flare", wx.flare.now || "–", wx.flare.max_class ? "last peak " + wx.flare.max_class + " " + stamp(wx.flare.max_time) : "")),
    h("div", { class: "two" },
      panel("Kp: last days and forecast", h("span", { class: "muted" }, "Dashed bars are the forecast"), barChart({ max: 9, yTicks: [0, 3, 5, 7, 9], label: "Kp index by three-hour period", data: kp.map((p) => { const d = day(p.t), first = d !== lastDay; lastDay = d; return { v: p.kp, faded: p.forecast, color: p.kp >= 5 ? "#F06464" : p.kp >= 4 ? "#D0851C" : "#5B8DEF", top: p.kp >= 5 ? "G" + Math.min(5, Math.floor(p.kp) - 4) : "", x: first ? d.split(",")[0].split(" ")[0] : "", tip: [stamp(p.t) + " to " + hm(new Date(p.t).getTime() + 108e5), "Kp " + num(p.kp, 2) + (p.forecast ? " (forecast)" : ""), p.kp >= 5 ? G[Math.min(5, Math.floor(p.kp) - 4)] : p.kp >= 4 ? "Unsettled" : "Quiet"] }; }) })),
      panel("Bands now", h("span", { class: "muted" }, "Estimate"), h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Band"), h("th", null, "By day"), h("th", null, "By night"))), h("tbody", null, wx.bands.map((b) => h("tr", null, h("td", { class: "call-cell" }, b.name), h("td", null, tag(...GRADE[b.day])), h("td", null, tag(...GRADE[b.night])))))), h("p", { class: "muted small" }, "A rule of thumb from solar flux and Kp, not a measurement. The FT8 list under Live shows what really arrives."))),
    panel("Alert scales", null, h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Day"), h("th", null, "Radio blackout"), h("th", null, "Particle storm"), h("th", null, "Magnetic storm"))), h("tbody", null, h("tr", null, h("td", null, "Now"), h("td", null, scale("R", wx.today.r)), h("td", null, scale("S", wx.today.s)), h("td", null, scale("G", wx.today.g))),
      wx.outlook.map((o) => h("tr", null, h("td", null, day(o.date + "T12:00:00Z", "UTC")), h("td", null, o.r_minor_prob ? `R1–R2: ${o.r_minor_prob}%, R3+: ${o.r_major_prob}%` : "–"), h("td", null, o.s_prob ? o.s_prob + "%" : "–"), h("td", null, scale("G", o.g) || "–"))))))),
    panel("Alerts in the last week", null, wx.alerts.length ? wx.alerts.map((a) => h("details", { class: "alert" }, h("summary", null, tag(a.kind === "alert" ? "bad" : a.kind === "summary" ? "none" : "warn", a.kind[0].toUpperCase() + a.kind.slice(1)), " ", a.title, h("span", { class: "muted" }, " " + stamp(a.t))), h("pre", { class: "acars-text" }, a.text))) : h("p", { class: "muted" }, "None"), wx.bulletin && h("p", { class: "muted" }, wx.bulletin)),
    h("p", { class: "muted" }, "Data: NOAA Space Weather Prediction Center, " + ago(wx.updated) + (wx.failed.length ? ". Not available last time: " + wx.failed.join(", ") : "") + ". ", action("Update now", "Updating…", async () => { wx = await post("/api/spaceweather/refresh"); drawHF(); })));
}
async function loadProp() {
  try { propData = await api("/api/prop"); drawProp(); } catch (_) { /* ignore */ }
}
function drawProp() {
  if (!pbox || !propData) return;
  const spots = propData.spots || [];
  const errs = Object.entries(propData.errors || {});
  if (!propData.enabled) {
    fill(pbox, h("p", { class: "muted" }, "Propagation reports (PSK Reporter, WSPRnet, RBN) are turned off in Settings."));
    return;
  }
  fill(pbox,
    h("div", { class: "orbit-bar" },
      tag("good", "Read-only" + (propData.target ? " · " + propData.target : "")),
      propData.updated && h("span", { class: "muted small" }, "Updated " + ago(propData.updated)),
      h("span", { class: "muted small" }, propData.upload_enabled ? "Spot upload ON" : "Spot upload OFF"),
      action("Refresh spots", "Fetching…", async () => { propData = await post("/api/prop/refresh"); drawProp(); })),
    errs.length > 0 && h("p", { class: "muted small" }, "Unavailable: " + errs.map(([k, v]) => `${k} (${v})`).join(", ")),
    spots.length ? h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" },
      h("thead", null, h("tr", null, h("th", null, "Network"), h("th", null, "Band"), h("th", null, "Mode"), h("th", null, "TX"), h("th", null, "RX"), h("th", { class: "num" }, "SNR"), h("th", null, "Time"))),
      h("tbody", null, spots.slice(0, 30).map((s) => h("tr", null,
        h("td", null, tag("fair", s.source)),
        h("td", { class: "call-cell" }, s.band || (s.freq_mhz ? s.freq_mhz.toFixed(3) : "–")),
        h("td", null, s.mode || "–"),
        h("td", { class: "call-cell" }, s.sender || "–", s.grid && h("div", { class: "muted small" }, s.grid)),
        h("td", null, s.receiver || "–"),
        h("td", { class: "num" }, s.snr == null ? "–" : num(s.snr) + " dB"),
        h("td", { class: "time-cell" }, stamp(s.time)))))))
      : h("p", { class: "muted" }, "No propagation reports yet. Set a callsign or grid square in Settings, or click Refresh spots."),
    h("p", { class: "muted small spacer-top" }, "Propagation telemetry from PSK Reporter, WSPRnet (wspr.live), and Reverse Beacon Network (not meteorology). Turn on or off under Settings → Radiofax & HF data."));
}
async function loadHF() { wx = await api("/api/spaceweather"); drawHF(); }
export const hf = {
  id: "hf", label: "Shortwave",
  build(root) {
    hbox = h("div"); pbox = h("div"); bnow = h("div");
    hmap = new GeoMap({ world: true, span: 360, label: "Day and night with beacons", draw(c, m) {
      m.night(c, sunAt);
      const live = new Map(BANDS.map((f, i) => [beaconAt(i, now()), f]));
      BEACONS.forEach((b, i) => { const [x, y] = m.xy(b[2], b[3]), f = live.get(i); c.fillStyle = f ? "#FFB44C" : "#8EA0B8"; c.beginPath(); c.arc(x, y, f ? 5 : 3, 0, 7); c.fill(); if (f) m.text(c, b[0] + " " + f.toFixed(1), x + 8, y + 4); m.hits.push({ x, y, label: b[0] + ", " + b[1] }); });
      drawStation(c, m, station());
    } });
    add(root, [head("Shortwave and space weather", "How the sun treats the HF bands today."), hbox,
      panel("Amateur propagation reports (PSK Reporter · WSPRnet · RBN)", null, pbox),
      h("div", { class: "two" }, panel("Beacons to test the bands", null, bnow, h("p", { class: "muted small" }, "Eighteen stations take turns in Morse code, each stepping from 100 W down to 0.1 W. Hearing one proves that path is open. Some may be off the air.")), panel("Day and night", null, h("div", { class: "map-panel" }, hmap.node), h("p", { class: "muted small" }, "Paths along the edge of night are often strongest.")))]);
  },
  show() { loadHF().catch((e) => fill(hbox, empty(e.message))); loadProp(); drawBeacons(); loadSky().then((s) => { sunAt = s.subsolar; hmap.redraw(); }).catch(() => { }); },
  tick(n) { drawBeacons(); const k = Math.floor(now() / 10000); if (k !== slot) { slot = k; hmap.redraw(); } if (n % 300 === 0) this.show(); }
};
on("spacewx", () => S.view === "hf" && loadHF().catch(() => { }));
on("prop", () => S.view === "hf" && loadProp());
on("timemode", () => { drawHF(); drawProp(); });
