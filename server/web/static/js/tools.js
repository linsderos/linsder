// Small helpers for the bench. Everything here works without internet.
import { S, h, fill, add, head, panel, chips, num, station, located, toGrid, fromGrid, distBearing, compass } from "./core.js";
import { airports } from "./map.js";

const field = (label, input) => h("label", { class: "field" }, h("span", null, label), input);
const box = (type, value, on, more) => h("input", { type, value, oninput: on, ...more });

// Understands a grid square, "51.5 -0.1", or an airport by code or name.
export function findPlace(text, air) {
  const v = text.trim(), up = v.toUpperCase(), g = fromGrid(v);
  if (g) return g;
  const m = /^(-?\d+(?:\.\d+)?)[\s,;]+(-?\d+(?:\.\d+)?)$/.exec(v);
  if (m) return Math.abs(m[1]) <= 90 && Math.abs(m[2]) <= 180 ? { lat: +m[1], lon: +m[2] } : null;
  const a = v && (air.find((x) => x[0] === up || x[1] === up) || air.find((x) => x[2].toUpperCase() === up));
  return a ? { lat: a[3], lon: a[4], name: a[2] } : null;
}
function place() {
  const out = h("div"), inp = box("text", "", () => run(), { placeholder: "IO91, 51.5 -0.1, EGLL or LHR", spellcheck: "false" });
  let air = [];
  airports().then((a) => { air = a; run(); }).catch(() => { });
  const run = () => {
    const v = inp.value.trim(), st = station();
    if (!v) { fill(out, located() && h("p", { class: "muted" }, `This station is in ${toGrid(st.lat, st.lon)}.`)); return; }
    const p = findPlace(v, air), name = p && p.name;
    if (!p) { fill(out, h("p", { class: "muted" }, "Not a grid square, position or airport code I know.")); return; }
    const d = distBearing(st.lat, st.lon, p.lat, p.lon);
    fill(out, h("dl", { class: "kvs" }, [name && ["Place", name], ["Position", p.lat.toFixed(4) + ", " + p.lon.toFixed(4)], ["Grid", toGrid(p.lat, p.lon)], ["Distance", Math.round(d.km).toLocaleString("en-GB") + " km"], ["Point your antenna to", num(d.deg) + "° " + compass(d.deg)], ["Long way round", num((d.deg + 180) % 360) + "°, " + Math.round(40030 - d.km).toLocaleString("en-GB") + " km"]].filter(Boolean).map(([k, x]) => h("div", { class: "kv" }, h("dt", null, k), h("dd", null, x)))));
  };
  run();
  return panel("Distance and direction", null, field("Grid square, position or airport", inp), out);
}
function antenna() {
  const out = h("div"), f = box("number", "137.9", () => run(), { step: "0.001", min: "0.1" });
  const preset = chips(() => [["137.9", "Weather sat"], ["145.825", "Space station"], ["131.725", "ACARS"], ["1090", "ADS-B"], ["14.074", "20 m FT8"], ["9.996", "RWM"]], () => f.value, (v) => { f.value = v; run(); }, "Preset");
  const len = (m) => m >= 1 ? m.toFixed(2) + " m" : (m * 100).toFixed(1) + " cm";
  const run = () => {
    const w = 299.792458 / +f.value;
    if (!isFinite(w) || w <= 0) { fill(out, h("p", { class: "muted" }, "Enter a frequency.")); return; }
    preset.redraw();
    fill(out, h("dl", { class: "kvs" }, [["Wavelength", len(w)], ["Quarter-wave rod", len(w / 4 * 0.95)], ["Half-wave dipole", len(w / 2 * 0.95) + " in total"], ["V-dipole, each leg", len(w / 4 * 0.98) + ", 120° apart"], ["Quarter wave in RG-58", len(w / 4 * 0.66)]].map(([k, x]) => h("div", { class: "kv" }, h("dt", null, k), h("dd", null, x)))),
      h("p", { class: "muted small" }, "Thin wire in the open, shortened by 5% for the end effect. For Meteor and the space station, lay the V flat with its opening to the south or north."));
  };
  run();
  return panel("Antenna lengths", null, field("Frequency, MHz", f), preset, out);
}
function horizon() {
  const out = h("div"), a = box("number", "35000", () => run(), { min: "0" }), b = box("number", "10", () => run(), { min: "0" });
  const run = () => { const m = +a.value * 0.3048, g = +b.value; fill(out, h("p", null, "Radio horizon: ", h("strong", null, num(4.12 * (Math.sqrt(Math.max(0, m)) + Math.sqrt(Math.max(0, g)))) + " km"))); };
  run();
  return panel("How far can I hear an aircraft", null, h("div", { class: "form-grid" }, field("Aircraft height, feet", a), field("Your antenna, metres above ground", b)), out);
}
function units() {
  const out = h("div"), v = box("number", "100", () => run()), kind = h("select", { onchange: () => run() }, [["ft", "feet"], ["kt", "knots"], ["dbm", "dBm"], ["c", "°C"], ["mi", "nautical miles"]].map(([x, t]) => h("option", { value: x }, t)));
  const run = () => {
    const x = +v.value;
    const r = { ft: () => num(x * 0.3048, 1) + " m", kt: () => num(x * 1.852, 1) + " km/h = " + num(x * 0.514444, 1) + " m/s", dbm: () => { const w = 10 ** (x / 10) / 1000; return w.toPrecision(3) + " W = " + (Math.sqrt(w * 50) * 1e6).toPrecision(3) + " µV at 50 Ω"; }, c: () => num(x * 1.8 + 32, 1) + " °F", mi: () => num(x * 1.852, 1) + " km" }[kind.value];
    fill(out, h("p", null, h("strong", null, r())));
  };
  run();
  return panel("Units", null, h("div", { class: "form-grid" }, field("Value", v), field("From", kind)), out);
}
const FREQS = [["137.900", "Meteor-M2 3 and 4 weather pictures (backup 137.100)", "sat"], ["145.825", "Space station and satellite APRS", "sat"], ["145.800", "Space station voice and slow-scan pictures", "sat"], ["437.800", "Space station repeater", "sat"], ["436.795", "SO-50 voice repeater", "sat"], ["435.640", "RS-44, middle of the SSB band", "sat"],
  ["144.800", "APRS in Europe, Africa and Russia", "ham"], ["144.390", "APRS in North America", "ham"], ["144.640", "APRS in China", "ham"], ["145.175", "APRS in Australia", "ham"], ["145.570", "APRS in Brazil", "ham"], ["7.074", "FT8 40 m", "ham"], ["10.136", "FT8 30 m", "ham"], ["14.074", "FT8 20 m", "ham"], ["21.074", "FT8 15 m", "ham"], ["28.074", "FT8 10 m", "ham"], ["7.078", "JS8 40 m", "ham"], ["14.078", "JS8 20 m", "ham"], ["14.230", "Slow-scan pictures 20 m", "ham"], ["14.100", "NCDXF beacons (also 18.110, 21.150, 24.930, 28.200)", "ham"], ["145.500", "FM calling channel", "ham"],
  ["1090.000", "ADS-B aircraft positions", "air"], ["131.550", "ACARS in North America and worldwide", "air"], ["131.525", "ACARS Europe", "air"], ["131.725", "ACARS Europe, main", "air"], ["131.825", "ACARS Europe", "air"], ["136.975", "VDL mode 2, the digital follow-up to ACARS", "air"], ["121.500", "Aviation emergency", "air"], ["8.891", "HF air traffic, North Atlantic (USB)", "air"],
  ["4.996", "RWM time signal, Moscow (also 9.996 and 14.996)", "time"], ["10.000", "WWV and BPM time signals (also 5 and 15)", "time"],
  ["156.800", "Marine channel 16, calling and distress", "sea"], ["161.975", "AIS ship positions (also 162.025)", "sea"], ["0.518", "NAVTEX, at the very edge of this receiver's range", "sea"]];
const KINDS = [["all", "All"], ["sat", "Satellites"], ["ham", "Amateur radio"], ["air", "Aviation"], ["sea", "Sea"], ["time", "Time"]];
function freqs() {
  let k = "all", q = "";
  const body = h("tbody"), draw = () => fill(body, FREQS.filter((f) => (k === "all" || f[2] === k) && (!q || (f[0] + f[1]).toLowerCase().includes(q))).sort((a, b) => a[0] - b[0]).map((f) => h("tr", null, h("td", { class: "num call-cell" }, f[0]), h("td", null, f[1]))));
  draw();
  return panel("Useful frequencies, MHz", h("input", { type: "search", placeholder: "Search", "aria-label": "Search frequencies", oninput: (e) => { q = e.target.value.toLowerCase(); draw(); } }), chips(() => KINDS, () => k, (v) => { k = v; draw(); }, "Kind"), h("table", { class: "data-table compact" }, body));
}
export const tools = { id: "tools", label: "Tools", build(root) { add(root, [head("Tools", "Quick answers that also work without internet."), h("div", { class: "two" }, h("div", null, place(), horizon(), units()), h("div", null, antenna())), freqs()]); } };
