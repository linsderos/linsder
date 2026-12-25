// The station clock, its comparison with atomic clocks, and the radio clock.
import { S, h, fill, add, on, emit, api, post, head, panel, action, stat, tag, empty, hms, longDay, stamp, num, now, ago, station, syncClock, toast, ask } from "./core.js";
import { s } from "./charts.js";

let c = null, utc, loc, locDay, utcDay, extra, sync, labs, radio, pickSt, pickMin, raf = 0, listen;
const sign = (v, d = 1) => (v > 0 ? "+" : "") + num(v, d);

function face() {
  if (S.view !== "clock") { raf = 0; return; }
  raf = requestAnimationFrame(face);
  const t = now();
  utc.firstChild.textContent = hms(t, "UTC"); utc.lastChild.textContent = "." + Math.floor(t % 1000 / 100);
  loc.textContent = hms(t, S.zone);
}
function sidereal(t, lon) { const d = t / 86400000 + 2440587.5 - 2451545; return ((280.46061837 + 360.98564736629 * d + lon) % 360 + 360) % 360 / 15; }
function dates() {
  const t = now(), d = new Date(t), start = Date.UTC(d.getUTCFullYear(), 0, 1), th = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate() + 3 - (d.getUTCDay() + 6) % 7)), lst = sidereal(t, station().lon);
  utcDay.textContent = longDay(t, "UTC"); locDay.textContent = longDay(t, S.zone);
  fill(extra, stat("Day of the year", Math.floor((t - start) / 864e5) + 1), stat("Week", 1 + Math.round(((th - new Date(Date.UTC(th.getUTCFullYear(), 0, 4))) / 864e5 - 3 + (new Date(Date.UTC(th.getUTCFullYear(), 0, 4)).getUTCDay() + 6) % 7) / 7)),
    stat("Julian date", (t / 864e5 + 2440587.5).toFixed(5)), stat("Star time here", String(Math.floor(lst)).padStart(2, "0") + ":" + String(Math.floor(lst % 1 * 60)).padStart(2, "0"), "local sidereal time"), stat("Unix time", Math.floor(t / 1000)));
}
function draw() {
  if (S.view !== "clock" || !c) return;
  const k = c.chrony;
  fill(sync, !c.sane ? tag("bad", "The date is not set yet") : !k.available ? tag("warn", "The time service does not answer") : k.synced ? tag("good", "Following internet time") : tag("warn", "Not synchronised yet"),
    k.available && k.synced && h("span", null, `Off by ${num(Math.abs(k.offset_ms), 2)} ms, certain to ${num(k.max_error_ms)} ms`),
    k.available && h("span", { class: "muted" }, `Source ${k.reference || "none"}, level ${k.stratum}, ${k.usable} of ${k.sources} servers in use. This computer's crystal runs ${num(Math.abs(k.freq_ppm), 1)} ppm ${k.freq_ppm < 0 ? "slow" : "fast"}, which is corrected.`),
    h("span", { class: "muted" }, S.clockError === null ? "" : `The clock on your own device is ${Math.abs(S.clockOffset) < 1000 ? num(Math.abs(S.clockOffset)) + " ms" : num(Math.abs(S.clockOffset) / 1000, 1) + " s"} ${S.clockOffset > 0 ? "behind" : "ahead"} (± ${num(S.clockError)} ms).`));
  const rows = c.readings;
  fill(labs, rows.length ? [c.median_ms != null && h("p", null, h("strong", null, Math.abs(c.median_ms) < 25 ? "This clock agrees with the atomic clocks" : "This clock is off"), `: middle difference ${sign(c.median_ms, 2)} ms, checked ${ago(c.checked_at)}.`),
    h("table", { class: "data-table compact" }, h("thead", null, h("tr", null, h("th", null, "Laboratory"), h("th", { class: "num" }, "Difference"), h("th", { class: "num" }, "Certain to"), h("th", null, "Its source"))),
      h("tbody", null, rows.map((r) => h("tr", null, h("td", null, r.lab || r.host, r.lab && h("div", { class: "muted small" }, r.host)), r.error ? h("td", { colspan: 3 }, tag("bad", r.error)) : [h("td", { class: "num" }, sign(r.offset_ms, 2) + " ms"), h("td", { class: "num" }, "± " + num(r.delay_ms / 2, 1) + " ms"), h("td", null, r.stratum === 1 ? tag("good", "Atomic " + (r.ref_id || "")) : tag("fair", "Level " + r.stratum))]))))] : h("p", { class: "muted" }, "Compare this clock directly with the national laboratories that keep atomic time."));
  drawRadio();
}
function profile(r) { // one second of signal, averaged
  const W = 600, H = 120, svg = s("svg", { viewBox: `0 0 ${W} ${H + 18}`, class: "svg-chart", role: "img", "aria-label": "Signal strength through one second" });
  for (const x of [0, 250, 500, 750, 1000]) svg.append(s("line", { x1: x * W / 1000, x2: x * W / 1000, y1: 0, y2: H, class: "axis" }), s("text", { x: Math.min(W - 40, x * W / 1000 + 2), y: H + 14, class: "axis-text" }, x + " ms"));
  svg.append(s("path", { d: r.profile.map((v, i) => (i ? "L" : "M") + (i + 0.5) * W / r.profile.length + " " + (H - 4 - v * (H - 10)).toFixed(1)).join(""), fill: "none", stroke: "#5B8DEF", "stroke-width": 2 }));
  if (r.ticks && r.tick_ms != null) svg.append(s("line", { x1: r.tick_ms * W / 1000, x2: r.tick_ms * W / 1000, y1: 0, y2: H, class: "now-line" }), s("text", { x: r.tick_ms * W / 1000 + 5, y: 12, class: "bar-text" }, "tick"));
  return svg;
}
function drawRadio() {
  const r = c.radio, on = S.status && S.status.radio.mode === "timesig", st = c.stations.find((x) => x.id === pickSt.value);
  fill(listen, h("p", { class: "muted small" }, st ? st.hint : ""),
    on ? h("div", { class: "btn-row" }, tag("live", "Listening"), action("Stop", "Stopping…", async () => { await post("/api/clock/stop"); }))
      : action("Listen now", "Starting…", async () => { await post("/api/clock/listen", { station: pickSt.value, minutes: +pickMin.value }); toast("The receiver switches to the time signal, then returns to what it did before"); }, "btn-primary"));
  if (!r) { fill(radio, h("p", { class: "muted" }, "Not used yet. The receiver leaves its patrol for a few minutes and listens to a time signal on shortwave, which works without internet.")); return; }
  const cur = S.config ? S.config.sdr.ppm : null, want = cur === null ? null : cur + Math.round(r.ppm);
  fill(radio, h("p", null, h("strong", null, r.message), h("span", { class: "muted" }, ` ${r.name} on ${r.freq_mhz.toFixed(3)} MHz, ${ago(r.updated)}, ${r.seconds} s of signal`)),
    h("div", { class: "stats" }, stat("Sent now", r.expect), stat("Carrier", r.carrier ? tag("good", "Heard") : tag("none", "Not heard"), r.carrier ? num(r.carrier_db) + " dB over the noise" : ""),
      stat("Second tick", r.ticks ? tag("good", "Found") : tag("none", "Not found"), r.tick_ms != null ? num(r.tick_ms) + " ms after our second" : ""),
      r.offset_ms != null && stat("Radio minus this clock", sign(r.offset_ms, 0) + " ms", `certain to ± ${num(r.uncertainty_ms)} ms, after ${num(r.path_ms, 1)} ms of travel`),
      r.carrier && stat("Receiver error", sign(r.ppm, 2) + " ppm", sign(r.offset_hz, 1) + " Hz")),
    r.profile.length > 0 && h("div", null, h("div", { class: "muted small" }, "One second of the signal, averaged"), profile(r)),
    r.carrier && S.authed && want !== null && want !== cur && h("p", null, `The receiver's frequency setting is ${cur} ppm; ${want} ppm would fit better. `, action("Use " + want + " ppm", "Saving…", async () => { S.config = await api("/api/config", { method: "PUT", body: { sdr: { ppm: want } } }); toast("Saved"); draw(); })),
    h("p", { class: "muted small" }, "Radio proves the seconds and the frequency. It does not set this clock: the delay inside the receiver is only known to about ± 40 ms, while internet time is good to a few."));
}
async function load() { c = await api("/api/clock"); fillStations(); draw(); }
function fillStations() {
  if (pickSt.options.length || !c) return;
  add(pickSt, c.stations.map((x) => h("option", { value: x.id, selected: x.id === c.radio_station }, `${x.name}, ${x.place}, ${x.freq_mhz} MHz`)));
}
export const clock = {
  id: "clock", label: "Clock",
  build(root) {
    utc = h("div", { class: "clock-face" }, h("span", null, "--:--:--"), h("span", { class: "tenth" }, ".0")); loc = h("div", { class: "clock-face second" }, "--:--:--");
    utcDay = h("div", { class: "muted" }); locDay = h("div", { class: "muted" }); extra = h("div", { class: "stats" }); sync = h("div", { class: "orbit-bar" }); labs = h("div"); radio = h("div"); listen = h("div");
    pickSt = h("select", { "aria-label": "Time station", onchange: () => drawRadio() });
    pickMin = h("select", { "aria-label": "How long" }, [2, 5, 10, 20].map((m) => h("option", { value: String(m), selected: m === 5 }, m + " minutes")));
    add(root, [head("Clock"), h("div", { class: "clocks" }, h("div", { class: "panel" }, h("div", { class: "clock-label" }, "UTC"), utc, utcDay), h("div", { class: "panel" }, h("div", { class: "clock-label" }, "Local time"), loc, locDay)), sync, extra,
      h("div", { class: "two" }, panel("Atomic clocks", action("Compare now", "Asking…", async () => { c = await post("/api/clock/check"); draw(); }), labs),
        panel("Radio clock", null, h("div", { class: "filter-bar" }, pickSt, pickMin), listen, radio))]);
  },
  show() { dates(); load().catch((e) => toast(e.message, true)); if (S.authed && !S.config) api("/api/config").then((v) => { S.config = v; draw(); }).catch(() => { }); if (!raf) face(); },
  tick(n) { if (n % 5 === 0) dates(); if (n % (S.status && S.status.radio.mode === "timesig" ? 2 : 30) === 0) load().catch(() => { }); if (n % 600 === 0) syncClock().catch(() => { }); }
};
on("radio", () => S.view === "clock" && load().catch(() => { })); on("clock", draw);
