// Shared state, server access, time and small page helpers.

export const S = {
  authed: false, showcase: true, defaultPw: false,
  status: null, config: null, signals: [], aircraft: [], upcoming: [], decoded: [],
  view: "live", timeMode: "utc",
  zone: "UTC",
  clockOffset: 0, clockError: null // server minus browser, ms
};
try { S.timeMode = localStorage.getItem("timeMode") === "local" ? "local" : "utc"; } catch (_) { /* private window */ }

/* ---------- events between modules ---------- */
const subs = new Map();
export function on(type, fn) {
  if (!subs.has(type)) subs.set(type, new Set());
  subs.get(type).add(fn);
}
export function emit(type, data) {
  for (const fn of subs.get(type) || []) {
    try { fn(data); } catch (e) { console.error(type, e); }
  }
}

/* ---------- building the page ---------- */
export const $ = (id) => document.getElementById(id);

// h("div", {class: "x", onclick: fn}, "text", node). Text never becomes markup, which
// matters because most of it arrives by radio from strangers.
export function h(tag, props, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (v === null || v === undefined || v === false) continue;
    if (k === "class") n.className = v;
    else if (k === "style") Object.assign(n.style, v);
    else if (k === "data") Object.assign(n.dataset, v);
    else if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else if (k === "value" || k === "checked" || k === "disabled" || k === "hidden" || k === "selected") n[k] = v;
    else n.setAttribute(k, v === true ? "" : v);
  }
  add(n, kids);
  return n;
}
export function add(n, kids) {
  for (const k of [kids].flat(5)) {
    if (k === null || k === undefined || k === false) continue;
    n.append(k instanceof Node ? k : document.createTextNode(String(k)));
  }
  return n;
}
export function fill(n, ...kids) { n.replaceChildren(); return add(n, kids); }

export function panel(title, side, ...kids) {
  return h("section", { class: "panel" }, h("div", { class: "panel-head" }, h("h2", null, title), side), kids);
}
export function head(title, sub, ...side) {
  return h("div", { class: "view-head" }, h("div", null, h("h1", null, title), sub && h("p", { class: "view-sub" }, sub)), h("div", { class: "filter-bar" }, side));
}
export function chips(items, value, pick, label) {
  const row = h("div", { class: "chip-row", role: "group", "aria-label": label });
  const draw = () => fill(row, items().map(([id, text]) => h("button", {
    type: "button", class: "chip" + (value() === id ? " active" : ""), "aria-pressed": value() === id ? "true" : "false",
    onclick: () => { pick(id); draw(); }
  }, text)));
  draw();
  row.redraw = draw;
  return row;
}
export function stat(label, value, note, cls) {
  return h("div", { class: "stat " + (cls || "") }, h("div", { class: "stat-label" }, label), h("div", { class: "stat-value" }, value), note && h("div", { class: "stat-note" }, note));
}
// A state is always an icon plus a word, never colour alone.
const ICONS = { good: "✓", fair: "≈", warn: "!", bad: "✕", none: "–", live: "●" };
export function tag(kind, text) { return h("span", { class: "tag tag-" + kind }, h("span", { "aria-hidden": "true" }, ICONS[kind] || "•"), " ", text); }
export const empty = (text) => h("div", { class: "empty-state" }, text);
export const link = (href, text) => h("a", { href, target: "_blank", rel: "noopener noreferrer" }, text);

let toastTimer;
export function toast(msg, bad) {
  const t = $("toast");
  t.textContent = msg;
  t.classList.toggle("toast-bad", !!bad);
  t.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.hidden = true; }, bad ? 7000 : 3500);
}

export function ask(title, body, action, run) {
  $("confirm-title").textContent = title;
  $("confirm-body").textContent = body;
  $("confirm-ok").textContent = action;
  ask.run = run;
  $("confirm-dialog").showModal();
}

/* ---------- server ---------- */
export async function api(url, opts = {}) {
  const headers = { "X-Linsder": "1" };
  const init = { credentials: "same-origin", method: opts.method || (opts.body ? "POST" : "GET"), headers };
  if (opts.body) { headers["Content-Type"] = "application/json"; init.body = JSON.stringify(opts.body); }
  let res;
  try { res = await fetch(url, init); } catch (_) { throw new Error("The station does not answer"); }
  let data = null;
  if ((res.headers.get("content-type") || "").includes("json")) { try { data = await res.json(); } catch (_) { /* cut off */ } }
  if (!res.ok) {
    if (res.status === 401 && url !== "/api/login" && url !== "/api/password") emit("locked");
    const e = new Error((data && data.error) || "The station answered with error " + res.status);
    e.status = res.status; e.data = data;
    throw e;
  }
  return data;
}
export const post = (url, body) => api(url, { method: "POST", body: body || {} });
export async function apiForm(url, formData) {
  let res;
  try { res = await fetch(url, { method: "POST", credentials: "same-origin", headers: { "X-Linsder": "1" }, body: formData }); }
  catch (_) { throw new Error("The station does not answer"); }
  let data = null;
  if ((res.headers.get("content-type") || "").includes("json")) { try { data = await res.json(); } catch (_) { /* ignore */ } }
  if (!res.ok) {
    if (res.status === 401) emit("locked");
    throw new Error((data && data.error) || "Upload failed with error " + res.status);
  }
  return data;
}

// Runs a button's work once, with the button locked meanwhile.
export function busy(btn, work) {
  return async () => {
    if (btn.disabled) return;
    if (!S.authed) { emit("signin"); return; }
    const text = btn.textContent;
    btn.disabled = true;
    btn.textContent = btn.dataset.busy || "Working…";
    try { await work(); } catch (e) { toast(e.message, true); }
    btn.disabled = false;
    btn.textContent = text;
  };
}
export function action(text, busyText, work, cls) {
  const b = h("button", { type: "button", class: "btn " + (cls || "btn-small"), data: { busy: busyText } }, text);
  b.addEventListener("click", busy(b, work));
  return b;
}

/* ---------- time ---------- */
export const now = () => Date.now() + S.clockOffset;
const ms = (t) => typeof t === "number" ? t : new Date(t).getTime();
const fmts = new Map();
function dtf(zone, opts) {
  const key = zone + JSON.stringify(opts);
  if (!fmts.has(key)) {
    try { fmts.set(key, new Intl.DateTimeFormat("en-GB", { timeZone: zone, hourCycle: "h23", ...opts })); } catch (_) { fmts.set(key, new Intl.DateTimeFormat("en-GB", { timeZone: "UTC", hourCycle: "h23", ...opts })); }
  }
  return fmts.get(key);
}
export const zoneNow = () => S.timeMode === "local" ? S.zone : "UTC";
export const zoneName = () => S.timeMode === "local" ? "local" : "UTC";
function show(t, zone, opts) { const v = ms(t); return isFinite(v) ? dtf(zone, opts).format(v) : "–"; }
export const hms = (t, zone) => show(t, zone || zoneNow(), { hour: "2-digit", minute: "2-digit", second: "2-digit" });
export const hm = (t, zone) => show(t, zone || zoneNow(), { hour: "2-digit", minute: "2-digit" });
export const day = (t, zone) => show(t, zone || zoneNow(), { weekday: "short", day: "numeric", month: "short" });
export const longDay = (t, zone) => show(t, zone, { weekday: "long", day: "numeric", month: "long", year: "numeric" });
export const dayYear = (t, zone) => show(t, zone || zoneNow(), { day: "numeric", month: "short", year: "numeric" });
export const dayKey = (t, zone) => show(t, zone || zoneNow(), { year: "numeric", month: "2-digit", day: "2-digit" });
export const stamp = (t) => (dayKey(t) === dayKey(now()) ? "" : day(t) + " ") + hm(t);
export function span(sec) {
  sec = Math.max(0, Math.round(sec));
  const d = Math.floor(sec / 86400), hr = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60), s = sec % 60;
  if (d > 1) return d + " days";
  if (d) return "1 day " + hr + " h";
  if (hr) return hr + " h " + String(m).padStart(2, "0") + " min";
  if (m) return m + " min" + (m < 10 ? " " + String(s).padStart(2, "0") + " s" : "");
  return s + " s";
}
export const ago = (t) => { const s = (now() - ms(t)) / 1000; return s < 5 ? "just now" : span(s) + " ago"; };
export const num = (v, d = 0) => v === null || v === undefined || !isFinite(v) ? "–" : Number(v).toFixed(d);

// The browser's own clock may be wrong, so every time shown comes from the station.
export async function syncClock() {
  let best = null;
  for (let i = 0; i < 4; i++) {
    const a = performance.now(), wall = Date.now();
    const r = await api("/api/time");
    const trip = performance.now() - a;
    if (!best || trip < best.trip) best = { trip, off: r.ms - (wall + trip / 2) };
  }
  S.clockOffset = best.off;
  S.clockError = best.trip / 2;
  emit("clock");
}

/* ---------- geography ---------- */
export const station = () => (S.status && S.status.station) || { lat: 0, lon: 0 };
export const located = () => { const s = station(); return !!(s.lat || s.lon); }; // nobody lives at 0, 0
const R = Math.PI / 180;
export function distBearing(la1, lo1, la2, lo2) {
  const a = Math.sin((la2 - la1) * R / 2) ** 2 + Math.cos(la1 * R) * Math.cos(la2 * R) * Math.sin((lo2 - lo1) * R / 2) ** 2;
  const y = Math.sin((lo2 - lo1) * R) * Math.cos(la2 * R), x = Math.cos(la1 * R) * Math.sin(la2 * R) - Math.sin(la1 * R) * Math.cos(la2 * R) * Math.cos((lo2 - lo1) * R);
  return { km: 12742 * Math.asin(Math.min(1, Math.sqrt(a))), deg: (Math.atan2(y, x) / R + 360) % 360 };
}
export function destination(lat, lon, deg, km) {
  const d = km / 6371, b = deg * R, p = lat * R;
  const q = Math.asin(Math.sin(p) * Math.cos(d) + Math.cos(p) * Math.sin(d) * Math.cos(b));
  const l = lon * R + Math.atan2(Math.sin(b) * Math.sin(d) * Math.cos(p), Math.cos(d) - Math.sin(p) * Math.sin(q));
  return [q / R, ((l / R + 540) % 360) - 180];
}
export const compass = (d) => ["N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"][Math.round(((d % 360) + 360) % 360 / 22.5) % 16];
export function toGrid(lat, lon) {
  const x = lon + 180, y = lat + 90;
  if (!(x >= 0 && x < 360 && y >= 0 && y < 180)) return "";
  const A = "ABCDEFGHIJKLMNOPQRSTUVWX";
  return A[Math.floor(x / 20)] + A[Math.floor(y / 10)] + Math.floor(x % 20 / 2) + Math.floor(y % 10) + A[Math.floor(x % 2 * 12)].toLowerCase() + A[Math.floor(y % 1 * 24)].toLowerCase();
}
export function fromGrid(g) {
  const m = /^([A-R])([A-R])(\d)(\d)(?:([A-X])([A-X]))?$/i.exec(g.trim());
  if (!m) return null;
  const c = (s) => s.toUpperCase().charCodeAt(0) - 65;
  let lon = c(m[1]) * 20 - 180 + m[3] * 2, lat = c(m[2]) * 10 - 90 + +m[4];
  if (m[5]) { lon += c(m[5]) / 12 + 1 / 24; lat += c(m[6]) / 24 + 1 / 48; } else { lon += 1; lat += 0.5; }
  return { lat, lon };
}

/* ---------- radio modes ---------- */
export const MODES = {
  auto: "Auto patrol", ft8: "FT8", js8: "JS8", aprs: "APRS", sat_aprs: "Sat packet",
  acars: "ACARS", adsb: "ADS-B", meteor: "Weather sat", timesig: "Radio clock",
  radiofax: "Radiofax", navtex: "NAVTEX", rtty: "RTTY", cw: "CW", hf_packet: "HF packet", idle: "Idle"
};
export const modeName = (id) => MODES[id] || id || "Idle";
export const badge = (id) => h("span", { class: "mode-badge b-" + (/^[a-z0-9_]+$/.test(id || "") ? id : "x") }, modeName(id));
