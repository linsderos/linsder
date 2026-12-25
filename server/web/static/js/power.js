// Battery, sleep, shutdown, restart, and the timetable that wakes the station again.
import { S, h, fill, add, on, api, post, head, panel, chips, stat, tag, empty, toast, ask, action, emit, now, hm, stamp, span, num, modeName, zoneNow } from "./core.js";
import { lineChart } from "./charts.js";

const NAME = { sleep: "Sleep", shutdown: "Shut down", reboot: "Restart" };
const DOING = { sleep: "Going to sleep", shutdown: "Shutting down", reboot: "Restarting" };
const DAYS = [[1, "Mon"], [2, "Tue"], [3, "Wed"], [4, "Thu"], [5, "Fri"], [6, "Sat"], [0, "Sun"]];
const USED = "#D0851C", STORED = "#5B8DEF";
let R = null, root, box = {}, form, pick = { action: "sleep", when: "0", at: "", wake: "480", wakeAt: "" }, planKey = "";

/* ---------- shared with the top bar and the offline message ---------- */
export function batteryIcon(b) {
  const level = h("i"); level.style.width = Math.max(4, Math.min(100, b.percent)) + "%";
  return h("span", { class: "bat" + (b.percent <= 15 && !b.on_ac ? " low" : ""), "aria-hidden": "true" }, level);
}
export const batteryState = (b) => b.state === "charging" ? "Charging" : b.state === "discharging" ? "On battery" : b.state === "full" ? "Full" : "Plugged in";
export function planText(p) {
  const left = Math.max(0, (new Date(p.at) - now()) / 1000);
  return DOING[p.action] + (left < 1 ? " now" : " in " + span(left)) + (p.wake ? ", waking " + stamp(p.wake) : p.action === "reboot" ? "" : ", until someone presses the power button");
}
export async function cancelPlan() { R = await post("/api/power/cancel"); if (S.status && S.status.power) S.status.power.plan = null; emit("status"); toast("Cancelled"); }

// The next moment the station's own clock shows this time.
function next(time, after) {
  const mins = (t) => { const [a, b] = hm(t, S.zone).split(":").map(Number); return a * 60 + b; };
  const [a, b] = time.split(":").map(Number), want = a * 60 + b, start = Math.floor(after / 6e4) * 6e4;
  let t = start + ((want - mins(start) + 1440) % 1440 || 1440) * 6e4;
  const off = (want - mins(t) + 2160) % 1440 - 720; // the clocks may change in between
  return t + off * 6e4;
}
const planned = () => {
  const at = pick.when === "at" ? (pick.at ? next(pick.at, now()) : NaN) : now() + pick.when * 6e4;
  let wake = null;
  if (pick.action !== "reboot") {
    if (pick.wake === "at") wake = pick.wakeAt ? next(pick.wakeAt, at) : NaN;
    else if (pick.wake === "pass") wake = R && R.next_pass ? new Date(R.next_pass.start) - 24e4 : NaN;
    else if (pick.wake !== "0") wake = at + pick.wake * 6e4;
  }
  return { at, wake };
};

/* ---------- drawing ---------- */
function drawNow() {
  const b = S.status && S.status.power;
  if (!b || !box.now) return;
  if (!b.present) { fill(box.now, empty("This computer reports no battery.")); return; }
  const left = b.minutes_left ? span(b.minutes_left * 60) : "–", avg = R ? R.avg_watts : b.watts;
  fill(box.now, h("div", { class: "power-main" },
    h("div", { class: "power-big" }, h("strong", null, num(b.percent), h("small", null, "%")), batteryIcon(b)),
    h("div", { class: "power-side" }, h("div", null, tag(b.state === "discharging" ? (b.percent <= 15 ? "bad" : "warn") : "good", batteryState(b))),
      h("p", null, b.state === "discharging" ? (b.minutes_left ? left + " left, empty around " + hm(now() + b.minutes_left * 6e4) : "Working out the time left") : b.state === "charging" ? (b.minutes_left ? "Full in about " + left : "Charging") : "Running from the mains"))),
    h("div", { class: "stats" }, stat(b.state === "charging" ? "Charging with" : "Using", num(b.watts, 1) + " W", b.state === "discharging" ? "5 min average " + num(avg, 1) + " W" : b.state === "charging" ? "into the battery" : "not measurable on mains"),
      stat("Energy left", num(b.wh_left, 1) + " Wh", "of " + num(b.wh_full, 1) + " Wh"), stat("Voltage", num(b.volts, 2) + " V"), stat("Battery health", num(b.health) + "%", "was " + num(b.wh_new, 1) + " Wh when new"),
      R && R.mhz ? stat("Processor", num(R.mhz) + " MHz", R.screen === "off" ? "screen is off" : "screen is on") : null));
}
function drawPlan() {
  const p = S.status && S.status.power && S.status.power.plan;
  if (!box.plan) return;
  const key = JSON.stringify([p, R && R.waiting, R && R.next_sleep, S.authed]);
  if (p && key === planKey) { box.count.textContent = planText(p); return; }
  planKey = key;
  if (p) fill(box.plan, h("div", { class: "plan-line" }, h("div", null, box.count = h("strong", null, planText(p)), h("p", { class: "muted" }, { user: "Set by hand.", schedule: "From the timetable.", battery: "Battery guard." }[p.why], p.note ? " " + p.note + "." : "")), S.authed && action("Cancel", "Cancelling…", cancelPlan, "btn-primary")));
  else fill(box.plan, h("p", { class: "muted plan-idle" }, R && R.waiting ? "The timetable is holding: " + R.waiting + "." : R && R.next_sleep ? "Next timetable sleep: " + stamp(R.next_sleep) + "." : "Nothing is scheduled. The station stays on."));
}
function drawPick() {
  if (!box.say) return;
  const { at, wake } = planned(), ok = isFinite(at) && (wake === null || isFinite(wake));
  box.wakeRow.hidden = pick.action === "reboot"; box.at.hidden = pick.when !== "at"; box.wakeAt.hidden = pick.wake !== "at";
  const notes = [];
  if (pick.action === "shutdown" && wake === null) notes.push("Someone then has to press the power button to start it again.");
  if (pick.action === "sleep" && wake === null) notes.push("It then sleeps until someone opens it or presses a key.");
  if (R && wake !== null && R.missed[pick.action]) notes.push(pick.action === "sleep" ? (R.light ? "Last time the alarm did not wake this computer. The next try uses a lighter sleep, which needs more power. " : "Last time the alarm did not wake this computer. ") + "Stay near it, and choose 2 minutes. The timetable waits until this has worked." : "Last time the alarm did not start this computer. Do not rely on it.");
  else if (R && wake !== null && !R.proven[pick.action]) notes.push(`The alarm has not yet been seen to wake this computer from ${pick.action === "sleep" ? "sleep" : "a full shutdown"}. Make the first try while someone is near it.`);
  if (R && R.busy) notes.push(R.busy + ". This would cut it off.");
  if (pick.wake === "pass" && R && R.next_pass && pick.action !== "reboot") notes.push("Wakes 4 minutes before " + R.next_pass.name + " rises.");
  fill(box.say, h("p", null, h("strong", null, !ok ? "Choose a time" : NAME[pick.action] + (at - now() < 6e4 ? " now" : " " + stamp(at)) + (pick.action === "reboot" ? "" : wake === null ? ", no wake-up" : ", wake " + stamp(wake) + ` (${span((wake - at) / 1000)} off)`))), notes.map((t) => h("p", { class: "muted small" }, t)));
  box.go.disabled = !ok || !S.authed;
  box.go.textContent = pick.when === "0" ? NAME[pick.action] + " now" : "Schedule it";
}
function go() {
  const { at, wake } = planned(), body = { action: pick.action };
  if (pick.when === "at") body.at = new Date(at).toISOString(); else body.in_min = Number(pick.when);
  if (pick.action !== "reboot") { if (pick.wake === "pass") body.wake_for_pass = true; else if (pick.wake === "at") body.wake_at = new Date(wake).toISOString(); else if (pick.wake !== "0") body.wake_in_min = Number(pick.wake); }
  ask(NAME[pick.action] + (pick.when === "0" ? " now?" : " later?"), box.say.textContent, pick.when === "0" ? NAME[pick.action] : "Schedule it", async () => {
    try { R = await post("/api/power/plan", body); S.status.power.plan = R.plan; emit("status"); draw(); } catch (e) { toast(e.message, true); }
  });
}
function drawHistory() {
  const q = R.samples;
  if (q.length < 3) { fill(box.hist, empty("The history appears after a few minutes of running.")); return; }
  const x1 = now() / 1000, x0 = Math.min(q[0].t, x1 - 3600), hours = (x1 - x0) / 3600, step = [300, 600, 900, 1800, 3600, 7200, 10800, 14400].find((s) => (x1 - x0) / s <= (innerWidth <= 800 ? 5 : 9)) || 14400;
  const shift = (() => { const [a, b] = hm(0, zoneNow()).split(":").map(Number); return a * 3600 + b * 60; })(), xTicks = [];
  for (let t = Math.ceil((x0 + shift) / step) * step - shift; t < x1 - step / 6; t += step) xTicks.push(t);
  const fmtX = (t) => hm(t * 1000), top = Math.max(15, Math.ceil(Math.max(...q.map((p) => p.w)) / 5) * 5), common = { x0, x1, xTicks, fmtX, gap: 600 };
  const line = (f) => q.map((p) => [p.t, f(p)]), used = line((p) => p.ac ? null : p.w), charge = line((p) => p.ac && p.w > 0 ? p.w : null);
  const watts = [{ name: "Used", color: USED, pts: used }, { name: "Into the battery", color: STORED, pts: charge }].filter((s) => s.pts.some((p) => p[1] !== null));
  fill(box.hist,
    h("h3", null, "Battery, %"), lineChart({ ...common, series: [{ name: "Battery", color: STORED, pts: line((p) => p.p) }], y0: 0, y1: 100, yTicks: [0, 25, 50, 75, 100], fmtY: (v, full) => num(v, full ? 1 : 0) + (full ? "%" : ""), label: "Battery charge over the last " + num(hours) + " hours" }),
    watts.length ? [h("h3", null, watts.length > 1 ? "Power, W" : watts[0].name === "Used" ? "Power used, W" : "Charging power, W"), lineChart({ ...common, series: watts, y0: 0, y1: top, yTicks: Array.from({ length: Math.floor(top / (top > 20 ? 10 : 5)) + 1 }, (_, i) => i * (top > 20 ? 10 : 5)), fmtY: (v, full) => num(v, full ? 1 : 0) + (full ? " W" : ""), label: "Power in watts" })] : null,
    h("p", { class: "muted small" }, "Gaps are times when the station was asleep or off. On mains the battery cannot tell how much the computer uses."));
}
function drawUsage() {
  const u = Object.entries(R.usage).sort((a, b) => b[1] - a[1]), max = Math.max(1, ...u.map((x) => x[1]));
  fill(box.usage, u.length ? h("div", { class: "use-list" }, u.map(([id, w]) => { const i = h("i"); i.style.width = w / max * 100 + "%"; return h("div", { class: "use-row" }, h("span", null, id === "idle" ? "Receiver off" : modeName(id)), h("span", { class: "use-bar" }, i), h("strong", null, num(w, 1) + " W")); })) : empty("Measured while running on battery."),
    R.avg_watts > 0 && R.battery.state === "discharging" ? h("p", { class: "muted small" }, `A full battery lasts about ${span(R.battery.wh_full / R.avg_watts * 3600)} at the present rate.`) : null);
}
function drawEvents() {
  const by = { alarm: ["good", "Alarm"], person: ["none", "By hand"], restart: ["good", "Restarted"], demo: ["none", "Demo"] };
  fill(box.events, R.events.length ? h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, ["What", "Off", "Back", "Woken by", "Battery used"].map((t) => h("th", null, t)))),
    h("tbody", null, [...R.events].reverse().map((e) => h("tr", null, h("td", { class: "call-cell" }, NAME[e.action]), h("td", { class: "time-cell" }, stamp(e.off)), h("td", { class: "time-cell" }, e.back ? stamp(e.back) : "–"), h("td", null, e.error ? tag("bad", e.error) : e.missed ? tag("bad", "By hand, alarm failed") : e.by ? tag(...(by[e.by] || by.person)) : "–"), h("td", { class: "num" }, e.used_wh ? num(e.used_wh, 1) + " Wh" : "–")))))) : empty("No sleep, shutdown or restart yet."));
}
function draw() { if (S.view !== "power" || !root) return; drawNow(); drawPlan(); drawPick(); if (R) { drawHistory(); drawUsage(); drawEvents(); } }

/* ---------- timetable and battery guard ---------- */
const F = (name, label, input, note) => h("label", { class: "field" }, h("span", null, label), Object.assign(input, { name }), note && h("small", { class: "muted" }, note));
const check = (name, label) => h("label", { class: "check-item full" }, h("input", { type: "checkbox", name }), h("span", null, label));
const KEYS = ["schedule_on", "sleep_at", "wake_at", "only_on_battery", "wake_for_passes", "low_percent", "low_action", "economy"];
function buildForm() {
  return form = h("form", { class: "panel form-grid", onsubmit: save, autocomplete: "off" }, h("h2", { class: "full" }, "Timetable and battery guard"),
    check("schedule_on", "Sleep and wake every day by timetable"),
    F("sleep_at", "Sleep at", h("input", { type: "time", required: true })), F("wake_at", "Wake at", h("input", { type: "time", required: true })),
    h("div", { class: "field full" }, h("span", null, "On these days"), h("div", { class: "check-row" }, DAYS.map(([v, t]) => h("label", { class: "check-item" }, h("input", { type: "checkbox", name: "day", value: v }), t)))),
    check("wake_for_passes", "Wake early for satellite passes that are due to be recorded, then sleep again"), check("only_on_battery", "Only when running on battery"),
    F("low_percent", "Battery guard acts at, %", h("input", { type: "number", min: 0, max: 50, required: true }), "0 turns it off. Prevents a sudden power loss that could damage stored data."), F("low_action", "Battery guard does", h("select", null, h("option", { value: "shutdown" }, "Shut down"), h("option", { value: "sleep" }, "Sleep"))),
    check("economy", "Slow the processor down on battery. Recordings always run at full speed."),
    h("div", { class: "form-actions full" }, h("button", { type: "submit", class: "btn btn-primary" }, "Save timetable")));
}
async function loadForm() {
  if (!S.authed) return;
  S.config = await api("/api/config");
  const c = S.config.power, e = form.elements;
  for (const k of KEYS) if (e[k].type === "checkbox") e[k].checked = c[k]; else e[k].value = c[k];
  form.querySelectorAll("[name=day]").forEach((d) => { d.checked = c.days.includes(Number(d.value)); });
}
async function save(ev) {
  ev.preventDefault();
  const e = form.elements, p = {};
  for (const k of KEYS) p[k] = e[k].type === "checkbox" ? e[k].checked : k === "low_percent" ? Number(e[k].value) : e[k].value.slice(0, 5);
  p.days = [...form.querySelectorAll("[name=day]:checked")].map((d) => Number(d.value));
  if (p.schedule_on && !p.days.length) { toast("Choose at least one day", true); return; }
  try { S.config = await api("/api/config", { method: "PUT", body: { power: p } }); toast("Timetable saved"); await load(); } catch (x) { toast(x.message, true); }
}

async function load() { R = await api("/api/power"); draw(); }
function gate() { if (!root) return; form.hidden = !S.authed; box.ctl.hidden = !S.authed; box.sign.hidden = S.authed; if (S.authed && S.view === "power") loadForm().catch((e) => toast(e.message, true)); }

export const power = {
  id: "power", label: "Power",
  build(el) {
    root = el;
    for (const k of ["now", "plan", "say", "hist", "usage", "events"]) box[k] = h("div");
    const time = (key) => h("input", { type: "time", class: "time-in", "aria-label": key === "at" ? "Start time" : "Wake-up time", value: pick[key], oninput: (e) => { pick[key] = e.target.value; drawPick(); } });
    const row = (label, key, items, extra) => h("div", { class: "pick-row" }, h("span", { class: "muted" }, label), chips(() => items, () => pick[key], (v) => { pick[key] = v; drawPick(); }, label), extra);
    box.at = time("at"); box.wakeAt = time("wakeAt");
    box.go = h("button", { type: "button", class: "btn btn-primary", onclick: go }, "Sleep now");
    box.wakeRow = row("Wake up", "wake", [["0", "No"], ["2", "2 min (test)"], ["60", "1 h"], ["240", "4 h"], ["480", "8 h"], ["pass", "Before next recording"], ["at", "At…"]], box.wakeAt);
    box.ctl = h("div", { class: "panel" }, h("h2", null, "Sleep, shut down or restart"), row("Do", "action", [["sleep", "Sleep"], ["shutdown", "Shut down"], ["reboot", "Restart"]]),
      row("When", "when", [["0", "Now"], ["15", "15 min"], ["30", "30 min"], ["60", "1 h"], ["120", "2 h"], ["at", "At…"]], box.at), box.wakeRow, h("div", { class: "pick-end" }, box.say, box.go));
    box.sign = h("div", { class: "empty-state" }, h("p", null, "Sign in to put the station to sleep or change the timetable."), h("button", { type: "button", class: "btn btn-primary", onclick: () => emit("signin") }, "Sign in"));
    add(el, [head("Power"), h("div", { class: "panel" }, box.now, box.plan), box.sign, box.ctl, buildForm(), panel("Last 24 hours", null, box.hist), h("div", { class: "two" }, panel("Power by receiver mode", null, box.usage), panel("Past sleeps and restarts", null, box.events))]);
  },
  show() { planKey = ""; draw(); load().catch((e) => toast(e.message, true)); gate(); },
  tick(n) { drawPlan(); if (n % 10 === 0) drawPick(); if (n % 60 === 0) load().catch(() => { }); }
};
let lastPlan = "";
on("status", () => {
  const p = JSON.stringify(S.status.power && S.status.power.plan || null);
  if (S.view === "power" && root) { drawNow(); drawPlan(); if (p !== lastPlan) load().catch(() => { }); }
  lastPlan = p;
});
on("auth", gate); on("timemode", draw);
