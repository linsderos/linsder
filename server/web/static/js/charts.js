// Small charts drawn as SVG, each with a hover read-out.
import { h } from "./core.js";

const NS = "http://www.w3.org/2000/svg";
export function s(tag, attrs, ...kids) {
  const n = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs || {})) if (v !== null && v !== undefined) n.setAttribute(k, v);
  for (const k of kids.flat(4)) if (k !== null && k !== undefined && k !== false) n.append(k instanceof Node ? k : document.createTextNode(String(k)));
  return n;
}
function tipBox(svg) {
  const tip = h("div", { class: "chart-tip", hidden: true });
  const box = h("div", { class: "chart" }, svg, tip);
  box.show = (html, x, y) => {
    tip.replaceChildren(...html.map((t) => h("div", null, t)));
    tip.hidden = false;
    const r = box.getBoundingClientRect();
    tip.style.left = Math.max(0, Math.min(r.width - tip.offsetWidth, x + 12)) + "px";
    tip.style.top = Math.max(0, y - tip.offsetHeight - 8) + "px";
  };
  box.hide = () => { tip.hidden = true; };
  svg.addEventListener("pointerleave", box.hide);
  return box;
}

// Drawing width in real pixels, so chart text keeps its size on phones and wide screens.
const room = (share) => innerWidth <= 800 ? Math.max(300, innerWidth - 60) : Math.max(320, (Math.min(innerWidth, 1650) - 216) * share - 34);

// Lines over one shared axis. series: [{name, color, pts: [[x, y]…]}]. A missing value (null)
// or a hole wider than gap breaks the line.
export function lineChart({ series, x0, x1, y0, y1, xTicks, yTicks, fmtX, fmtY, marks = [], label, base, gap = Infinity }) {
  const W = room(1), H = innerWidth <= 800 ? 210 : 270, L = 38, Rr = 12, T = 12, B = 26;
  const X = (v) => L + (v - x0) / (x1 - x0) * (W - L - Rr), Y = (v) => T + (y1 - v) / (y1 - y0) * (H - T - B);
  const svg = s("svg", { viewBox: `0 0 ${W} ${H}`, class: "svg-chart", role: "img", "aria-label": label });
  if (base !== undefined) svg.append(s("rect", { x: L, y: Y(base), width: W - L - Rr, height: Math.max(0, H - B - Y(base)), fill: "rgba(2,5,12,0.35)" }));
  for (const t of yTicks) svg.append(s("line", { x1: L, x2: W - Rr, y1: Y(t), y2: Y(t), class: t === base ? "axis-strong" : "axis" }), s("text", { x: L - 6, y: Y(t) + 4, class: "axis-text", "text-anchor": "end" }, fmtY(t)));
  for (const t of xTicks) svg.append(s("text", { x: X(t), y: H - 8, class: "axis-text", "text-anchor": "middle" }, fmtX(t)));
  for (const m of marks) if (m.x >= x0 && m.x <= x1) svg.append(s("line", { x1: X(m.x), x2: X(m.x), y1: T, y2: H - B, class: "now-line" }), s("text", { x: X(m.x) + 4, y: T + 10, class: "axis-text" }, m.text));
  for (const q of series) svg.append(s("path", { d: q.pts.map(([a, b], i) => { const p = q.pts[i - 1]; return b === null ? "" : (p && p[1] !== null && a - p[0] <= gap ? "L" : "M") + X(a).toFixed(1) + " " + Y(b).toFixed(1); }).join(""), fill: "none", stroke: q.color, "stroke-width": 2, "stroke-linejoin": "round" }));
  const cur = s("line", { y1: T, y2: H - B, class: "cursor", visibility: "hidden" });
  svg.append(cur);
  const box = tipBox(svg);
  svg.addEventListener("pointermove", (e) => {
    const r = svg.getBoundingClientRect(), v = x0 + ((e.clientX - r.left) / r.width * W - L) / (W - L - Rr) * (x1 - x0);
    if (v < x0 || v > x1) { box.hide(); cur.setAttribute("visibility", "hidden"); return; }
    let i = 0;
    series[0].pts.forEach(([a], k) => { if (Math.abs(a - v) < Math.abs(series[0].pts[i][0] - v)) i = k; });
    cur.setAttribute("x1", X(series[0].pts[i][0])); cur.setAttribute("x2", X(series[0].pts[i][0])); cur.setAttribute("visibility", "visible");
    box.show([fmtX(series[0].pts[i][0], true), ...series.filter((q) => q.pts[i][1] !== null).map((q) => q.name + " " + fmtY(q.pts[i][1], true))], e.clientX - r.left, e.clientY - r.top);
  });
  svg.addEventListener("pointerleave", () => cur.setAttribute("visibility", "hidden"));
  if (series.length > 1) box.prepend(h("div", { class: "legend" }, series.map((q) => h("span", null, h("i", { style: { background: q.color } }), q.name))));
  return box;
}

// Bars. data: [{v, color, faded, top, tip: [..], x: label under the bar or ""}]
export function barChart({ data, max, yTicks, fmtY = String, label, height = 200 }) {
  const W = room(0.49), H = height, L = 30, T = 18, B = 24, bw = (W - L) / data.length;
  const Y = (v) => T + (1 - v / max) * (H - T - B);
  const svg = s("svg", { viewBox: `0 0 ${W} ${H}`, class: "svg-chart", role: "img", "aria-label": label });
  for (const t of yTicks) svg.append(s("line", { x1: L, x2: W, y1: Y(t), y2: Y(t), class: "axis" }), s("text", { x: L - 6, y: Y(t) + 4, class: "axis-text", "text-anchor": "end" }, fmtY(t)));
  const box = tipBox(svg);
  data.forEach((d, i) => {
    const x = L + i * bw + 1, w = Math.max(1, bw - 2), y = Y(d.v), ht = Math.max(1, H - B - y), r = Math.min(4, w / 2, ht);
    svg.append(s("path", { d: `M${x} ${H - B}v${-(ht - r)}q0 ${-r} ${r} ${-r}h${w - 2 * r}q${r} 0 ${r} ${r}v${ht - r}z`, fill: d.color, "fill-opacity": d.faded ? 0.45 : 1, stroke: d.faded ? d.color : "none", "stroke-dasharray": d.faded ? "3 2" : null }));
    if (d.top) svg.append(s("text", { x: x + w / 2, y: y - 4, class: "bar-text", "text-anchor": "middle" }, d.top));
    if (d.x) svg.append(s("text", x > W - 34 ? { x: W, y: H - 7, class: "axis-text", "text-anchor": "end" } : { x, y: H - 7, class: "axis-text" }, d.x));
    const hit = s("rect", { x: x - 1, y: T, width: bw, height: H - T - B, fill: "transparent" });
    if (d.tip) hit.addEventListener("pointermove", (e) => { const q = svg.getBoundingClientRect(); box.show(d.tip, e.clientX - q.left, e.clientY - q.top); });
    svg.append(hit);
  });
  return box;
}

// The sky as a compass: north up, east right, straight overhead in the middle.
export function skyPlot(arcs, dots, label) {
  const svg = s("svg", { viewBox: "-118 -118 236 236", class: "sky-plot", role: "img", "aria-label": label });
  const P = (az, el) => { const r = (90 - Math.max(0, el)) / 90 * 100, a = (az - 90) * Math.PI / 180; return [r * Math.cos(a), r * Math.sin(a)]; };
  for (const el of [0, 30, 60]) svg.append(s("circle", { r: (90 - el) / 90 * 100, class: el ? "sky-ring" : "sky-edge" }));
  svg.append(s("path", { d: "M-100 0H100M0 -100V100", class: "sky-ring" }));
  for (const [t, x, y] of [["N", 0, -106], ["E", 109, 4], ["S", 0, 114], ["W", -109, 4]]) svg.append(s("text", { x, y, class: "axis-text", "text-anchor": "middle" }, t));
  for (const el of [30, 60]) svg.append(s("text", { x: 3, y: -(90 - el) / 90 * 100 + 10, class: "sky-text" }, el + "°"));
  for (const a of arcs) {
    const p = a.pts.map((q) => P(q.az, q.el));
    if (p.length < 2) continue;
    svg.append(s("path", { d: p.map((q, i) => (i ? "L" : "M") + q[0].toFixed(1) + " " + q[1].toFixed(1)).join(""), fill: "none", stroke: a.color, "stroke-width": 2.5, "stroke-linecap": "round" }));
    const end = p[p.length - 1], b = p[Math.max(0, p.length - 4)], g = Math.atan2(end[1] - b[1], end[0] - b[0]);
    svg.append(s("path", { d: `M${end[0] + 5 * Math.cos(g)} ${end[1] + 5 * Math.sin(g)}L${end[0] + 5 * Math.cos(g + 2.4)} ${end[1] + 5 * Math.sin(g + 2.4)}L${end[0] + 5 * Math.cos(g - 2.4)} ${end[1] + 5 * Math.sin(g - 2.4)}Z`, fill: a.color }));
  }
  for (const d of dots) {
    if (d.el < 0) continue;
    const [x, y] = P(d.az, d.el);
    svg.append(s("circle", { cx: x, cy: y, r: d.r || 4, fill: d.color, stroke: "#1A2638", "stroke-width": 2 }, s("title", null, d.name)));
    if (d.text !== false) svg.append(s("text", { x: x > 60 ? x - 7 : x + 7, y: y + 3.5, class: "sky-name", "text-anchor": x > 60 ? "end" : "start" }, d.name));
  }
  return svg;
}

// How far the station has heard in each direction.
export function rangePlot(sectors, label) {
  const top = Math.max(50, ...sectors), step = top > 300 ? 100 : top > 120 ? 50 : 25, max = Math.ceil(top / step) * step;
  const svg = s("svg", { viewBox: "-118 -118 236 236", class: "sky-plot", role: "img", "aria-label": label });
  for (let r = step; r <= max; r += step) svg.append(s("circle", { r: r / max * 100, class: r === max ? "sky-edge" : "sky-ring" }), s("text", { x: 3, y: -r / max * 100 + 10, class: "sky-text" }, r + " km"));
  for (const [t, x, y] of [["N", 0, -106], ["E", 109, 4], ["S", 0, 114], ["W", -109, 4]]) svg.append(s("text", { x, y, class: "axis-text", "text-anchor": "middle" }, t));
  sectors.forEach((km, i) => {
    if (!km) return;
    const r = km / max * 100, a = (i * 10 - 89.3) * Math.PI / 180, b = (i * 10 - 80.7) * Math.PI / 180;
    svg.append(s("path", { d: `M0 0L${r * Math.cos(a)} ${r * Math.sin(a)}A${r} ${r} 0 0 1 ${r * Math.cos(b)} ${r * Math.sin(b)}Z`, fill: "#4FD1C5", "fill-opacity": 0.55 }, s("title", null, `${i * 10}° to ${i * 10 + 10}°: ${km} km`)));
  });
  return svg;
}

// The moon as it looks now. angle: 0 new, 180 full.
export function moonFace(lit, angle) {
  const waxing = angle < 180, k = 2 * lit - 1, r = 40;
  const side = waxing ? 1 : 0;
  const d = `M0 ${-r}A${r} ${r} 0 0 ${side} 0 ${r}A${Math.abs(k) * r} ${r} 0 0 ${k > 0 ? side : 1 - side} 0 ${-r}Z`;
  return s("svg", { viewBox: "-46 -46 92 92", class: "moon-face", role: "img", "aria-label": Math.round(lit * 100) + "% lit" }, s("circle", { r, fill: "#0E1623", stroke: "#2C3B52" }), s("path", { d, fill: "#E7E1D3" }));
}
