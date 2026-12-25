// Satellites: where they are, when they pass, how fresh the orbits are, and the pictures.
import { S, $, h, fill, add, on, emit, api, post, head, panel, chips, action, tag, empty, hms, hm, day, dayKey, stamp, num, now, span, ago, station, compass, distBearing, destination, toast } from "./core.js";
import { GeoMap, drawStation } from "./map.js";
import { skyPlot } from "./charts.js";

const KIND = { weather: "Weather", aprs: "Packet relay", fm: "FM voice", linear: "SSB / CW", data: "Data", image: "Pictures" };
let cat = [], gone = [], tle = null, heardAt = null, live = new Map(), sel = null, passSel = null, track = [], path = [], sun = null;
let map, next, sky, passes, list, orbit, detail, kind = "all", minEl = 10, only = false, q = "";
const sat = (id) => cat.find((c) => c.norad === id);
const mhz = (l) => l.freq_mhz.toFixed(3) + (l.up_mhz && l.up_mhz !== l.freq_mhz ? " ↓ " + l.up_mhz.toFixed(3) + " ↑" : "");
const upcoming = () => S.upcoming.filter((p) => new Date(p.los) > now());
const shown = (p) => { const c = sat(p.norad); return p.max_elevation >= minEl && (kind === "all" || p.kind === kind) && (!only || p.receive) && (!q || (p.satellite + " " + (c ? c.links.map((l) => l.mode + l.freq_mhz).join(" ") : "")).toLowerCase().includes(q)); };

export function activity(c) {
  const a = c.heard;
  if (!a) return h("span", { class: "muted" }, "No reports");
  if (a.heard > 0) return tag(a.heard > 4 ? "good" : "fair", `Heard ${a.heard}×, last ${a.last_hours < 2 ? "under 2 h" : a.last_hours < 48 ? "about " + a.last_hours + " h" : Math.round(a.last_hours / 24) + " days"} ago`);
  if (a.beacon > 0) return tag("fair", "Beacon only");
  return tag("bad", `Not heard (${a.missed} tries)`);
}
function freshness(c) {
  return { fresh: tag("good", num(c.age_hours / 24, 1) + " days"), usable: tag("fair", num(c.age_hours / 24, 0) + " days"), old: tag("warn", num(c.age_hours / 24, 0) + " days, too old"), none: tag("bad", "None") }[c.freshness];
}

export async function loadSats() {
  const d = await api("/api/satellites");
  cat = d.satellites; gone = d.not_tracked; tle = d.tle; heardAt = d.heard_at;
  drawAll();
}
async function loadLive() {
  try { const d = await api("/api/satellites/live"); live = new Map(d.satellites.map((s) => [s.norad, s])); } catch (_) { return; }
  if (S.view === "satellites" && map) { map.redraw(); tickNext(); }
}
async function loadSun() { try { sun = (await api("/api/sky")).subsolar; } catch (_) { /* date not set yet */ } }

function drawOrbit() {
  if (!orbit || !tle) return;
  const bits = { ok: tag("good", "Orbits up to date"), checking: tag("live", "Checking now"), error: tag("warn", tle.message), waiting: tag("warn", tle.message), never: tag("warn", tle.message) }[tle.state] || tag("none", tle.message);
  fill(orbit, bits, h("span", null, tle.total + " of " + cat.length + " satellites have an orbit"),
    tle.last_success && h("span", { class: "muted" }, "Downloaded " + ago(tle.last_success) + (tle.changed ? ", " + tle.changed + " changed" : "")),
    tle.next_check && new Date(tle.next_check) > now() && h("span", { class: "muted" }, "Next check in " + span((new Date(tle.next_check) - now()) / 1000)),
    action("Check for new orbits", "Checking…", async () => {
      try { const r = await post("/api/tle/check"); tle = r.tle; toast(tle.changed ? tle.changed + " satellites have newer orbits" : "Checked: nothing newer yet"); } catch (e) { if (e.data && e.data.tle) tle = e.data.tle; toast(e.message, e.status !== 409); }
      emit("reload");
    }));
}

function pickPass() {
  const list = upcoming();
  return list.find((p) => p.id === passSel) || list.find((p) => shown(p)) || list[0];
}
let nextNodes = null, nextID = "";
async function drawNext() {
  if (!next) return;
  const p = pickPass();
  if (!p) { fill(next, h("p", { class: "muted" }, S.upcoming.length ? "No pass fits the filters." : "No passes yet. They appear once the date is set and orbits are loaded.")); fill(sky); nextNodes = null; nextID = ""; return; }
  const c = sat(p.norad), l = c && c.links[0];
  nextNodes = { count: h("div", { class: "big-count" }), where: h("div", { class: "pass-now" }), p };
  fill(next, h("div", { class: "card-title" }, p.satellite, p.will_capture && tag("live", "Will be recorded"), p.visible && tag("good", "Visible to the eye")),
    nextNodes.count, nextNodes.where,
    h("dl", { class: "kvs" }, [["Rises", hms(p.aos) + " in the " + compass(p.az_aos) + " (" + num(p.az_aos) + "°)"], ["Highest", hms(p.tca) + ", " + num(p.max_elevation) + "° in the " + compass(p.az_max)], ["Sets", hms(p.los) + " in the " + compass(p.az_los) + " (" + num(p.az_los) + "°)"],
      ["Lasts", span((new Date(p.los) - new Date(p.aos)) / 1000)], ...(c ? c.links.slice(0, 3).map((k) => [k.mode, mhz(k) + " MHz" + (k.note ? ", " + k.note : "")]) : [])].map(([k, v]) => h("div", { class: "kv" }, h("dt", null, k), h("dd", null, v)))),
    c && c.note && h("p", { class: "muted" }, c.note), c && c.kind === "aprs" || c && c.heard ? h("div", null, activity(c)) : null);
  tickNext();
  if (nextID !== p.id) {
    nextID = p.id;
    path = [];
    try { path = (await api("/api/passes/" + encodeURIComponent(p.id) + "/path")).points; } catch (_) { /* over */ }
    if (nextID !== p.id) return;
  }
  drawSky(p);
}
function drawSky(p) {
  const v = live.get(p.norad), dots = [];
  if (v && v.el > 0) dots.push({ az: v.az, el: v.el, name: "now", color: "#E7E1D3", r: 5 });
  fill(sky, path.length > 1 ? skyPlot([{ pts: path.filter((x) => x.el >= -1), color: "#FFB44C" }], [{ ...path[0], name: hm(p.aos), color: "#FFB44C", r: 3 }, ...dots], "Path of " + p.satellite + " across the sky") : null);
}
function tickNext() {
  if (!nextNodes) return;
  const p = nextNodes.p, a = new Date(p.aos), z = new Date(p.los), t = now(), v = live.get(p.norad);
  nextNodes.count.textContent = t < a ? "in " + span((a - t) / 1000) : t < z ? "Up now, " + span((z - t) / 1000) + " left" : "Over";
  if (v) fill(nextNodes.where, v.el > 0 ? h("strong", null, `Look ${compass(v.az)} (${num(v.az)}°), ${num(v.el)}° up`) : "Below the horizon", h("span", { class: "muted" }, ` ${num(v.range_km)} km away` + (v.doppler_hz ? `, Doppler ${v.doppler_hz > 0 ? "+" : ""}${num(v.doppler_hz / 1000, 2)} kHz` : "")));
  if (t < z && t > a) drawSky(p);
}

function drawPasses() {
  if (!passes) return;
  const list = upcoming().filter(shown);
  let last = "";
  const best = pickPass();
  fill(passes, h("thead", null, h("tr", null, h("th", null, "Satellite"), h("th", null, "Rises"), h("th", null, "Sets"), h("th", { class: "num" }, "Highest"), h("th", null, "Way"), h("th", { class: "num" }, "MHz"), h("th", null, ""))),
    h("tbody", null, list.length ? list.slice(0, 120).map((p) => {
      const d = dayKey(p.aos), rows = [];
      if (d !== last) { last = d; rows.push(h("tr", { class: "day-row" }, h("td", { colspan: 7 }, day(p.aos)))); }
      const up = new Date(p.aos) <= now();
      rows.push(h("tr", { class: "click-row" + (best && p.id === best.id ? " picked" : ""), onclick: () => choosePass(p) },
        h("td", { class: "call-cell" }, h("button", { type: "button", class: "row-btn" }, p.satellite), h("div", { class: "muted small" }, KIND[p.kind] || p.kind)),
        h("td", { class: "time-cell" }, up ? "Up now" : hm(p.aos)), h("td", { class: "time-cell" }, hm(p.los)),
        h("td", { class: "num" }, h("span", { class: "el-bar" }, h("i", { style: { width: p.max_elevation / 0.9 + "%" } })), num(p.max_elevation) + "°"),
        h("td", null, compass(p.az_aos) + " → " + compass(p.az_los)), h("td", { class: "num" }, p.freq_mhz ? p.freq_mhz.toFixed(3) : "–"),
        h("td", null, p.will_capture && tag("live", "Record"), p.visible && tag("good", "Visible"))));
      return rows;
    }) : h("tr", null, h("td", { colspan: 7 }, "No pass fits these filters in the next 36 hours."))));
}
function choosePass(p) { passSel = p.id; chooseSat(p.norad, true); drawPasses(); drawNext(); }
async function chooseSat(id, keep) {
  sel = id; track = [];
  if (!keep) { const p = upcoming().find((x) => x.norad === id); passSel = p ? p.id : null; drawPasses(); drawNext(); }
  drawCat();
  map && map.redraw();
  if (!id) return;
  try { const t = await api("/api/satellites/" + id + "/track"); if (sel === id) { track = t; map.redraw(); } } catch (_) { /* no orbit */ }
}

function drawMap(c, m) {
  m.night(c, sun);
  if (track.length) {
    const t = now() / 1000;
    for (const [pts, col, dash] of [[track.filter((p) => p.t <= t + 30), "rgba(255,180,76,0.35)", []], [track.filter((p) => p.t >= t - 30), "#FFB44C", []]]) {
      c.setLineDash(dash); c.beginPath(); m.path(c, pts.map((p) => [p.lat, p.lon])); c.strokeStyle = col; c.lineWidth = 1.8; c.stroke();
    }
  }
  const s = live.get(sel);
  if (s) { // the area that can hear it now
    const km = 6371 * Math.acos(6371 / (6371 + s.alt_km)), ring = [];
    for (let a = 0; a <= 360; a += 4) ring.push(destination(s.lat, s.lon, a, km));
    c.beginPath(); m.path(c, ring); c.strokeStyle = "#E7E1D3"; c.setLineDash([4, 4]); c.lineWidth = 1.2; c.stroke(); c.setLineDash([]);
  }
  for (const v of live.values()) {
    const k = sat(v.norad);
    if (!k || (kind !== "all" && k.kind !== kind && v.norad !== sel)) continue;
    const [x, y] = m.xy(v.lat, v.lon), me = v.norad === sel, up = v.el > 0;
    c.fillStyle = me ? "#FFB44C" : up ? "#7BD389" : "#8EA0B8"; c.strokeStyle = "#0E1623"; c.lineWidth = 2;
    c.beginPath(); c.arc(x, y, me ? 6 : up ? 5 : 3.5, 0, 7); c.stroke(); c.fill();
    if (me || up || m.k > 6) m.text(c, k.name.replace(/ \(.*/, ""), x + 9, y + 4, up || me ? null : "#8EA0B8");
    m.hits.push({ x, y, id: v.norad, label: `${k.name}: ${num(v.alt_km)} km high, ${up ? num(v.el) + "° above your horizon" : "below your horizon"}` });
  }
  drawStation(c, m, station());
}

function toggle(id, key) {
  return async (e) => {
    if (!S.authed) { e.target.checked = !e.target.checked; emit("signin"); return; }
    const flag = key === "capture_satellites" ? "capture" : "hidden", set = cat.filter((c) => c[flag] && c.norad !== id).map((c) => c.norad), want = flag === "hidden" ? !e.target.checked : e.target.checked;
    if (want) set.push(id);
    try { await api("/api/config", { method: "PUT", body: { feeds: { [key]: set } } }); setTimeout(() => emit("reload"), 700); } catch (x) { toast(x.message, true); e.target.checked = !e.target.checked; }
  };
}
function drawCat() {
  if (!list) return;
  fill(list, h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Satellite"), h("th", null, "Down and up, MHz"), h("th", null, "Listener reports, 6 days"), h("th", null, "Orbit age"), h("th", null, "Show"), h("th", null, "Record"))),
    h("tbody", null, cat.filter((c) => (kind === "all" || c.kind === kind) && (!q || (c.name + c.norad).toLowerCase().includes(q))).map((c) => h("tr", { class: c.norad === sel ? "picked" : "" },
      h("td", null, h("button", { type: "button", class: "row-btn call-cell", onclick: () => chooseSat(c.norad) }, c.name), h("div", { class: "muted small" }, KIND[c.kind], c.note && ". " + c.note)),
      h("td", null, c.links.length ? c.links.map((l) => h("div", { class: "small" }, mhz(l) + " " + l.mode + (l.baud && l.baud < 20000 ? " " + l.baud : ""))) : "–"),
      h("td", null, activity(c)), h("td", null, freshness(c)),
      h("td", null, h("input", { type: "checkbox", checked: !c.hidden, "aria-label": "Show " + c.name, onchange: toggle(c.norad, "hidden_satellites") })),
      h("td", null, c.receive ? h("input", { type: "checkbox", checked: c.capture, "aria-label": "Record " + c.name, onchange: toggle(c.norad, "capture_satellites") }) : h("span", { class: "muted small" }, "–")))))),
    h("p", { class: "muted" }, heardAt ? "Reports come from radio amateurs worldwide (AMSAT status page, " + ago(heardAt) + "). " : "", "Record works for satellites this receiver can decode: weather pictures on 137 MHz and packets near 145.8 MHz."),
    h("details", null, h("summary", null, "Satellites people look for that are not here"), h("dl", { class: "kvs wide" }, gone.map((g) => h("div", { class: "kv" }, h("dt", null, g.name), h("dd", null, g.reason))))));
}
function drawAll() { if (S.view !== "satellites" || !map) return; drawOrbit(); drawPasses(); drawNext(); drawCat(); map.redraw(); }

export const satellites = {
  id: "satellites", label: "Satellites",
  build(root) {
    map = new GeoMap({ world: true, span: 360, label: "World map of satellites", draw: drawMap, pick: (hit) => chooseSat(hit ? hit.id : null) });
    next = h("div"); sky = h("div", { class: "center" }); passes = h("table", { class: "data-table" }); list = h("div"); orbit = h("div", { class: "orbit-bar" });
    add(root, [head("Satellites", null, h("input", { type: "search", placeholder: "Search name or mode", "aria-label": "Search satellites", oninput: (e) => { q = e.target.value.trim().toLowerCase(); drawPasses(); drawCat(); drawNext(); } }),
      chips(() => [["all", "All"], ...Object.entries(KIND)], () => kind, (v) => { kind = v; passSel = null; drawAll(); }, "Kind of satellite")), orbit,
    h("div", { class: "next-grid" }, h("div", { class: "panel" }, h("div", { class: "panel-head" }, h("h2", null, "Next pass")), h("div", { class: "next-in" }, next, sky)), h("div", { class: "panel map-panel" }, map.node)),
    h("p", { class: "muted legend-line" }, "Green: above your horizon. Grey: below it. Amber: chosen, with its path and the area that can hear it. Dark side: night."),
    h("div", { class: "view-head" }, h("h2", null, "Passes in the next 36 hours"), h("div", { class: "filter-bar" },
      h("label", { class: "inline" }, "At least ", h("select", { onchange: (e) => { minEl = +e.target.value; drawPasses(); drawNext(); } }, [0, 10, 20, 30, 45].map((v) => h("option", { value: String(v), selected: v === minEl }, v + "°")))),
      h("label", { class: "toggle-chip" }, h("input", { type: "checkbox", onchange: (e) => { only = e.target.checked; drawPasses(); drawNext(); } }), "Can be decoded here"))),
    h("div", { class: "table-wrap scroll-tall" }, passes), h("h2", { class: "section-title" }, "All satellites"), h("div", { class: "table-wrap pad" }, list)]);
  },
  async show() { drawAll(); loadLive(); loadSun().then(() => map.redraw()); try { await loadSats(); } catch (e) { toast(e.message, true); } },
  tick(n) { if (n % 2 === 0) loadLive(); else tickNext(); if (n % 60 === 0) { loadSun(); drawAll(); if (sel) chooseSat(sel, true); } }
};
on("tle", (t) => { tle = t; if (S.view === "satellites") { drawOrbit(); emit("reload"); } });
on("data", () => { if (S.view === "satellites") loadSats().catch(() => { }); });
on("timemode", drawAll);

/* ---------- pictures ---------- */
const QUALITY = { good: ["good", "Map lines match"], fair: ["fair", "Map lines nearly match"], poor: ["warn", "Map lines may be off"], wrong: ["bad", "Map lines left out"], unknown: ["none", "Map lines not checked"], none: ["none", "No map lines"] };
let grid, wantMap = true;
const media = (p, rel) => "/media/sat/" + encodeURIComponent(p.id) + "/" + rel.split("/").map(encodeURIComponent).join("/");
const nice = (f) => f.replace(/^.*\//, "").replace(/\.\w+$/, "").replace(/^msu_mr_(rgb_)?/i, "").replace(/_/g, " ");

function open(p) {
  const imgs = (p.products || []).filter((f) => !/_map\.\w+$/.test(f)), maps = new Set((p.products || []).filter((f) => /_map\.\w+$/.test(f)));
  const partner = (f) => { const m = f.replace(/(\.\w+)$/, "_map$1"); return maps.has(m) ? m : p.map_url && p.image_url === media(p, f) ? decodeURIComponent(p.map_url.split("/").slice(4).join("/")) : null; };
  let cur = imgs.find((f) => p.image_url === media(p, f)) || imgs.find((f) => decodeURIComponent(p.image_url).endsWith(f)) || imgs[0];
  const img = h("img", { class: "sat-full-img", alt: "Picture from " + p.satellite }), bar = h("div", { class: "filter-bar" }), all = h("div", { class: "chip-row" });
  const draw = () => {
    const m = cur && p.map_quality !== "wrong" ? partner(cur) : null, url = cur ? media(p, wantMap && m ? m : cur) : p.image_url;
    if (img.getAttribute("src") !== url) img.src = url;
    fill(bar, m ? chips(() => [["map", "With map lines"], ["plain", "Plain"]], () => wantMap ? "map" : "plain", (v) => { wantMap = v === "map"; draw(); }, "Map lines") : null, tag(...(QUALITY[p.map_quality] || QUALITY.none)), h("a", { class: "btn btn-small", href: url, target: "_blank", rel: "noopener" }, "Full size"));
    fill(all, imgs.map((f) => h("button", { type: "button", class: "chip" + (f === cur ? " active" : ""), onclick: () => { cur = f; draw(); } }, nice(f))));
  };
  draw();
  $("sat-dialog-title").textContent = p.satellite + ", " + day(p.timestamp) + " " + hm(p.timestamp);
  fill($("sat-dialog-body"), bar, img, h("p", { class: "muted" }, [p.max_elevation && num(p.max_elevation) + "° high", p.freq_mhz && p.freq_mhz.toFixed(3) + " MHz", p.map_note, p.notes].filter(Boolean).join(". ")), all);
  $("sat-dialog").showModal();
}
function drawImages() {
  if (S.view !== "pictures" || !grid) return;
  const soon = upcoming().filter((p) => p.receive === "meteor" && p.will_capture)[0];
  fill(grid, h("p", { class: "muted" }, soon ? `Next recording: ${soon.satellite}, ${stamp(soon.aos)}, ${num(soon.max_elevation)}° high.` : "No recording planned in the next 36 hours."),
    S.decoded.length ? h("div", { class: "pass-grid" }, S.decoded.map((p) => h("button", { type: "button", class: "sat-card", onclick: () => p.image_url && open(p) }, p.thumb_url || p.image_url ? h("img", { src: p.thumb_url || p.image_url, alt: "", loading: "lazy" }) : h("div", { class: "no-img" }, p.status === "live" ? "Receiving…" : "No picture"),
      h("div", { class: "sat-card-body" }, h("div", { class: "sat-card-title" }, p.satellite), h("div", { class: "sat-card-sub" }, stamp(p.timestamp) + ", " + num(p.max_elevation) + "° high"), p.image_url ? tag(...(QUALITY[p.map_quality] || QUALITY.none)) : h("div", { class: "muted small" }, p.notes || p.status))))) : empty("No pictures yet. Good Meteor passes are recorded and decoded by themselves."));
}
export const pictures = {
  id: "pictures", label: "Pictures",
  build(root) { grid = h("div"); add(root, [head("Weather pictures", "From Meteor-M2 3 and 4 on 137.9 MHz. Coastlines are green, borders yellow."), grid]); },
  show: drawImages
};
on("satpass", drawImages); on("data", drawImages); on("timemode", drawImages);
