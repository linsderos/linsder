// Starts the console: sign-in, live connection, page switching and the top bar.
import { S, $, h, on, emit, api, post, toast, now, hms, syncClock, modeName, num, ask, span, stamp, located } from "./core.js";
import { live, aprs } from "./live.js";
import { aircraft, acars } from "./air.js";
import { satellites, pictures, openActiveSat } from "./sats.js";
import { skyView, hf } from "./sky.js";
import { radiofax } from "./radiofax.js";
import { activity } from "./activity.js";
import { clock } from "./clock.js";
import { tools } from "./tools.js";
import { settings } from "./settings.js";
import { needsSetup, openSetup } from "./setup.js";
import { power, batteryIcon, batteryState, planText, cancelPlan } from "./power.js";

const VIEWS = [live, aircraft, acars, satellites, pictures, aprs, radiofax, hf, skyView, clock, tools, activity, power, settings];
const OLD = { flights: "aircraft", highlights: "live", station: "settings" }; // earlier bookmarks
const built = new Set();
let ready = false;

function go(id) {
  id = OLD[id] || id;
  const v = VIEWS.find((x) => x.id === id) || live;
  S.view = v.id;
  if (location.hash !== "#" + v.id) history.replaceState(null, "", "#" + v.id);
  for (const x of VIEWS) $("view-" + x.id).hidden = x !== v;
  document.querySelectorAll(".nav-link").forEach((a) => {
    const on = a.dataset.view === v.id;
    a.classList.toggle("active", on);
    if (on) { a.setAttribute("aria-current", "page"); a.scrollIntoView({ block: "nearest", inline: "center" }); } else a.removeAttribute("aria-current");
  });
  document.title = v.label + " · Linsder";
  if (!ready) return;
  if (!built.has(v.id)) { built.add(v.id); v.build($("view-" + v.id)); if (v === live) emit("status"); }
  if (v.show) v.show();
}

/* ---------- top bar ---------- */
function clocks() {
  const t = now();
  $("clock-utc").textContent = hms(t, "UTC");
  $("clock-local").textContent = hms(t, S.zone);
}
function bar() {
  const st = S.status;
  if (!st) return;
  const r = st.radio, y = st.sys;
  $("station-name").textContent = st.station.name || "Ground station";
  $("mode-pill-text").replaceChildren(modeName(r.mode), h("span", { class: "pill-freq" }, r.mode !== "idle" && r.freq_mhz ? " " + r.freq_mhz.toFixed(3) : ""));
  $("mode-pill").title = r.error || r.label || "";
  document.querySelector(".rx-dot").classList.toggle("live", !!r.running);
  document.querySelector(".rx-dot").classList.toggle("off", !r.running);
  const p = y && st.power, pill = $("bat-pill");
  pill.hidden = !(p && p.present);
  if (p && p.present) {
    pill.replaceChildren(batteryIcon(p), num(p.percent) + "%", ...(p.watts >= 0.3 ? [h("small", null, (p.state === "charging" ? "+" : "") + num(p.watts, 1) + " W")] : []));
    pill.title = batteryState(p) + (p.minutes_left ? ", " + span(p.minutes_left * 60) + (p.state === "charging" ? " to full" : " left") : "");
    pill.setAttribute("aria-label", "Battery " + num(p.percent) + " percent. " + pill.title);
  }
  if (p && p.plan) leaving = p.plan; else if (leaving && (now() < new Date(leaving.at) - 1500 || now() > new Date(leaving.at).getTime() + 6e5)) leaving = null;
  plan();
  const warn = [];
  if (p && p.present && p.state === "discharging" && (p.percent <= 15 || (p.minutes_left && p.minutes_left <= 30))) warn.push(`Battery at ${num(p.percent)}%${p.minutes_left ? ", about " + span(p.minutes_left * 60) + " left" : ""}. Plug the station in.`);
  if (y.data_persistent === false) warn.push("Storage is temporary: settings and pictures are lost at the next restart.");
  if (y.demo_mode) warn.push("Demo: everything shown is invented.");
  if (now() < Date.UTC(2026, 0, 1)) warn.push("The station's date is not set yet. It corrects itself once it reaches the internet.");
  if (y.disk_used_pct > 92) warn.push(`Storage is ${num(y.disk_used_pct)}% full.`);
  $("notice").hidden = !warn.length;
  $("notice").textContent = warn.join(" ");
}
// The action that is about to happen stays visible on every page, with a way to stop it.
let leaving = null;
function plan() {
  const p = S.status && S.status.power && S.status.power.plan;
  $("plan-bar").hidden = !p;
  if (p) { $("plan-text").textContent = planText(p); $("plan-cancel").hidden = !S.authed; }
}
function offline(on) {
  $("offline").hidden = !on;
  const gone = leaving && now() > new Date(leaving.at) - 3000;
  $("offline").textContent = !gone ? "No connection to the station. Trying again." : leaving.action === "reboot" ? "The station is restarting. This page reconnects by itself." : leaving.wake ? `The station is ${leaving.action === "sleep" ? "asleep" : "switched off"} until ${stamp(leaving.wake)}. This page reconnects by itself.` : `The station is ${leaving.action === "sleep" ? "asleep" : "switched off"} until someone presses its power button.`;
}
function auth() {
  $("auth-btn").textContent = S.authed ? "Sign out" : "Sign in";
  $("pw-banner").hidden = !needsSetup();
  $("pw-text").textContent = S.status && !located() ? "This station does not know where it is yet. Satellite passes, distances and sun times need its position." : "This station still uses its first password. Choose your own.";
  const locked = !S.showcase && !S.authed;
  $("auth-gate").hidden = !locked;
  $("app").inert = locked;
}

/* ---------- data ---------- */
let source, backoff = 1000, retry, heard = 0;
async function load() {
  const [st, sig, ac, ps] = await Promise.all([api("/api/status"), api("/api/signals?limit=400"), api("/api/aircraft"), api("/api/passes")]);
  S.status = st; S.signals = sig || []; S.aircraft = ac || []; S.upcoming = ps.upcoming || []; S.decoded = ps.decoded || [];
  S.authed = !!st.authenticated; S.showcase = st.showcase !== false; S.defaultPw = !!st.default_password;
  auth(); emit("status"); emit("data");
}
async function passes() { const p = await api("/api/passes"); S.upcoming = p.upcoming || []; S.decoded = p.decoded || []; emit("data"); }

function connect() {
  clearTimeout(retry);
  if (source) source.close();
  if (!S.showcase && !S.authed) return;
  const es = source = new EventSource("/api/events");
  let first = true;
  heard = Date.now();
  const hear = (type, fn) => es.addEventListener(type, (e) => { heard = Date.now(); let d; try { d = JSON.parse(e.data); } catch (_) { return; } fn(d); });
  es.onopen = () => { heard = Date.now(); backoff = 1000; offline(false); if (!first) load().catch(() => { }); first = false; };
  hear("status", (d) => { S.status = { ...d, authenticated: S.authed }; emit("status"); });
  hear("radio", (d) => { if (S.status) { S.status.radio = d; emit("radio"); bar(); } });
  hear("signal", (d) => { S.signals.unshift(d); S.signals.length = Math.min(S.signals.length, 600); emit("signal", d); });
  hear("aircraft", (d) => { S.aircraft = d || []; emit("aircraft"); });
  hear("satpass", (d) => { const i = S.decoded.findIndex((x) => x.id === d.id); if (i < 0) S.decoded.unshift(d); else S.decoded[i] = d; emit("satpass"); });
  hear("spectrum", (d) => emit("spectrum", d));
  hear("tle", (d) => emit("tle", d));
  hear("spacewx", () => emit("spacewx"));
  hear("radiofax", (d) => emit("radiofax", d));
  hear("bulletin", (d) => emit("bulletin", d));
  hear("prop", () => emit("prop"));
  hear("satlive", (d) => emit("satlive", d));
  hear("fr24", (d) => emit("fr24", d));
  es.onerror = () => {
    es.close();
    source = null;
    offline(true);
    retry = setTimeout(async () => { try { await load(); connect(); } catch (_) { /* tries again */ connect(); } }, backoff);
    backoff = Math.min(30000, backoff * 2);
  };
}
async function start() {
  await load();
  try { S.zone = (await api("/api/clock")).zone || S.zone; } catch (_) { /* keeps the default */ }
  syncClock().then(bar).catch(() => { });
  ready = true;
  connect();
  go((location.hash || "#live").slice(1));
}
async function signIn(password, err) {
  err.hidden = true;
  try {
    const r = await post("/api/login", { password });
    S.authed = true; S.defaultPw = !!r.default_password; S.entered = S.defaultPw ? password : "";
    auth();
    await start();
    emit("auth");
    if (needsSetup()) setTimeout(openSetup, 0);
    return true;
  } catch (e) { err.textContent = e.message; err.hidden = false; return false; }
}

/* ---------- start ---------- */
for (const v of VIEWS) {
  $("nav").append(h("a", { href: "#" + v.id, class: "nav-link", data: { view: v.id } }, v.label));
  $("main").append(h("section", { id: "view-" + v.id, class: "view", hidden: true }));
}
window.addEventListener("hashchange", () => go(location.hash.slice(1)));
const mark = () => { document.querySelectorAll("[data-tz]").forEach((n) => { const on = n.dataset.tz === S.timeMode; n.classList.toggle("on", on); n.setAttribute("aria-pressed", on ? "true" : "false"); }); };
document.querySelectorAll("[data-tz]").forEach((n) => n.addEventListener("click", () => {
  S.timeMode = n.dataset.tz; mark();
  try { localStorage.setItem("timeMode", S.timeMode); } catch (_) { /* private window */ }
  emit("timemode"); toast("Lists now show " + (S.timeMode === "utc" ? "UTC" : "local time"));
}));
mark();
$("bat-pill").addEventListener("click", () => { location.hash = "#power"; });
$("plan-cancel").addEventListener("click", () => cancelPlan().then(plan).catch((e) => toast(e.message, true)));
$("mode-pill").addEventListener("click", () => {
  const m = S.status && S.status.radio && S.status.radio.mode;
  if (m === "meteor" || m === "sat_aprs") openActiveSat();
  else location.hash = "#settings";
});
$("pw-go").addEventListener("click", openSetup);
const signin = () => { $("login-error").hidden = true; $("login-password").value = ""; if (!$("login-dialog").open) $("login-dialog").showModal(); };
$("auth-btn").addEventListener("click", async () => {
  if (!S.authed) { signin(); return; }
  try { await post("/api/logout"); } catch (e) { toast(e.message, true); return; }
  location.reload();
});
$("login-cancel").addEventListener("click", () => $("login-dialog").close());
$("login-form").addEventListener("submit", async (e) => { e.preventDefault(); if (await signIn($("login-password").value, $("login-error"))) { $("login-dialog").close(); toast("Signed in"); } });
$("gate-form").addEventListener("submit", async (e) => { e.preventDefault(); if (await signIn($("gate-password").value, $("gate-error"))) $("gate-password").value = ""; });
$("sat-dialog-close").addEventListener("click", () => $("sat-dialog").close());
$("confirm-cancel").addEventListener("click", () => $("confirm-dialog").close());
$("confirm-ok").addEventListener("click", () => { $("confirm-dialog").close(); emit("confirmed"); });
on("confirmed", () => ask.run && ask.run());
on("signin", signin);
on("auth", auth);
on("locked", () => { if (S.authed) { S.authed = false; auth(); } });
on("status", bar);
let again;
on("reload", () => { clearTimeout(again); again = setTimeout(() => passes().catch(() => { }), 600); });

let n = 0;
setInterval(() => {
  n++;
  clocks();
  plan();
  // A sleeping station never closes the connection, it just goes quiet.
  if (source && !document.hidden && Date.now() - heard > 20000) source.onerror();
  if (!ready || document.hidden) return;
  const v = VIEWS.find((x) => x.id === S.view);
  if (v && v.tick) try { v.tick(n); } catch (e) { console.error(e); }
  if (n % 600 === 0) passes().catch(() => { });
}, 1000);
document.addEventListener("visibilitychange", () => { if (!document.hidden && ready) { heard = Date.now(); syncClock().catch(() => { }); go(S.view); } });

(async () => {
  try { const s = await api("/api/session"); S.authed = s.authenticated; S.showcase = s.showcase !== false; S.defaultPw = s.default_password; } catch (_) { $("offline").hidden = false; }
  auth(); clocks();
  go((location.hash || "#live").slice(1));
  if (S.showcase || S.authed) start().catch((e) => { toast(e.message, true); retry = setTimeout(() => location.reload(), 8000); });
})();
