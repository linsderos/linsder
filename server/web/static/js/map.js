// An offline map: coastlines, borders and airports come from the station itself.
import { h } from "./core.js";

const files = {};
function lines(name) {
  files[name] ||= fetch("/geo/" + name + ".bin").then((r) => r.ok ? r.arrayBuffer() : Promise.reject(new Error("map"))).then((buf) => {
    const v = new DataView(buf), out = [];
    for (let p = 0; p + 2 <= buf.byteLength;) {
      const n = v.getUint16(p, true); p += 2;
      const a = new Float32Array(n * 2);
      let w = 999, e = -999, s = 999, t = -999;
      for (let i = 0; i < n; i++, p += 4) {
        const lon = a[i * 2] = v.getInt16(p, true) / 100, lat = a[i * 2 + 1] = v.getInt16(p + 2, true) / 100;
        w = Math.min(w, lon); e = Math.max(e, lon); s = Math.min(s, lat); t = Math.max(t, lat);
      }
      out.push({ a, w, e, s, n: t });
    }
    return out;
  });
  return files[name];
}
export function airports() {
  files.airports ||= fetch("/geo/airports.json").then((r) => r.json());
  return files.airports;
}

const RAD = Math.PI / 180;
const merc = (lat) => -Math.log(Math.tan(Math.PI / 4 + Math.max(-85, Math.min(85, lat)) * RAD / 2)) / RAD;
const unmerc = (y) => (2 * Math.atan(Math.exp(-y * RAD)) - Math.PI / 2) / RAD;
const wrap = (d) => ((d % 360) + 540) % 360 - 180;

export class GeoMap {
  // opts: world (whole earth, flat), lat, lon, span (degrees of longitude shown), draw(ctx, map), pick(hit), label
  constructor(opts) {
    this.o = opts;
    this.canvas = h("canvas", { class: "map-canvas", tabindex: "0", role: "img", "aria-label": opts.label || "Map" });
    this.tip = h("div", { class: "map-tip", hidden: true });
    const btn = (t, l, f) => h("button", { type: "button", class: "map-btn", "aria-label": l, title: l, onclick: f }, t);
    this.node = h("div", { class: "map " + (opts.world ? "map-world" : "") }, this.canvas, this.tip,
      h("div", { class: "map-tools" }, btn("+", "Zoom in", () => this.zoom(1.6)), btn("−", "Zoom out", () => this.zoom(1 / 1.6)), btn("⌂", "Home view", () => this.home())));
    this.hits = [];
    this.home(true);
    this.base = document.createElement("canvas");
    this.pointers = new Map();
    new ResizeObserver(() => this.resize()).observe(this.node);
    this.events();
    lines("coast").then((c) => { this.coast = c; this.moved(); }).catch(() => { });
    lines("borders").then((b) => { this.borders = b; this.moved(); }).catch(() => { });
    if (!opts.world) airports().then((a) => { this.air = a; this.moved(); }).catch(() => { });
  }
  y(lat) { return this.o.world ? -lat : merc(lat); }
  home(first) {
    this.cx = this.o.lon || 0;
    this.cy = this.y(this.o.lat || 0);
    this.k = this.w ? this.w / (this.o.span || 360) : 0;
    if (!first) this.moved();
  }
  center(lat, lon) { this.o.lat = lat; this.o.lon = lon; this.home(); }
  resize() {
    const r = this.node.getBoundingClientRect();
    if (!r.width || !r.height) return;
    const dpr = Math.min(2, window.devicePixelRatio || 1), old = this.w;
    this.w = r.width; this.h = r.height; this.dpr = dpr;
    for (const c of [this.canvas, this.base]) { c.width = Math.round(r.width * dpr); c.height = Math.round(r.height * dpr); }
    this.k = old ? this.k * this.w / old : this.w / (this.o.span || 360);
    this.moved();
  }
  limit() {
    this.k = Math.min(1800, Math.max(this.w / 360, this.k));
    if (this.o.world) {
      const half = this.h / 2 / this.k;
      this.cy = half >= 90 ? 0 : Math.max(-90 + half, Math.min(90 - half, this.cy));
    } else this.cy = Math.max(merc(84), Math.min(merc(-84), this.cy));
    this.cx = wrap(this.cx);
  }
  xy(lat, lon) { return [this.w / 2 + wrap(lon - this.cx) * this.k, this.h / 2 + (this.y(lat) - this.cy) * this.k]; }
  at(x, y) {
    const v = (y - this.h / 2) / this.k + this.cy;
    return { lat: this.o.world ? -v : unmerc(v), lon: wrap((x - this.w / 2) / this.k + this.cx) };
  }
  zoom(f, x = this.w / 2, y = this.h / 2) {
    const ox = (x - this.w / 2) / this.k + this.cx, oy = (y - this.h / 2) / this.k + this.cy;
    this.k *= f; this.limit();
    this.cx = ox - (x - this.w / 2) / this.k; this.cy = oy - (y - this.h / 2) / this.k;
    this.moved();
  }
  moved() { this.stale = true; this.redraw(); }
  redraw() {
    if (this.queued || !this.w) return;
    this.queued = true;
    requestAnimationFrame(() => { this.queued = false; this.paint(); });
  }
  paint() {
    this.limit();
    if (this.stale) { this.stale = false; this.paintBase(); }
    const c = this.canvas.getContext("2d");
    c.setTransform(1, 0, 0, 1, 0, 0);
    c.drawImage(this.base, 0, 0);
    c.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    c.font = "600 12px 'Barlow Semi Condensed', sans-serif";
    this.hits = [];
    this.o.draw && this.o.draw(c, this);
  }
  paintBase() {
    const c = this.base.getContext("2d");
    c.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    c.fillStyle = "#0E1623"; c.fillRect(0, 0, this.w, this.h);
    const west = this.cx - this.w / 2 / this.k, east = this.cx + this.w / 2 / this.k;
    const top = this.at(0, 0).lat, bottom = this.at(0, this.h).lat;
    // grid
    const step = [30, 15, 10, 5, 2, 1, 0.5].find((s) => s * this.k < 170) || 0.5;
    c.strokeStyle = "#182437"; c.lineWidth = 1; c.beginPath();
    for (let l = Math.ceil(west / step) * step; l <= east; l += step) { const x = this.w / 2 + (l - this.cx) * this.k; c.moveTo(x, 0); c.lineTo(x, this.h); }
    for (let l = Math.ceil(bottom / step) * step; l <= top; l += step) { const y = this.h / 2 + (this.y(l) - this.cy) * this.k; c.moveTo(0, y); c.lineTo(this.w, y); }
    c.stroke();
    const strokes = (set, color, width) => {
      if (!set) return;
      c.strokeStyle = color; c.lineWidth = width; c.lineJoin = "round"; c.beginPath();
      for (const off of [-360, 0, 360]) for (const p of set) {
        if (p.e + off < west || p.w + off > east || p.n < bottom || p.s > top) continue;
        const a = p.a;
        let px, py, down = false;
        for (let i = 0; i < a.length; i += 2) {
          const x = this.w / 2 + (a[i] + off - this.cx) * this.k, y = this.h / 2 + (this.y(a[i + 1]) - this.cy) * this.k;
          if (!down) { c.moveTo(x, y); down = true; px = x; py = y; } else if (i === a.length - 2 || Math.abs(x - px) + Math.abs(y - py) > 0.8) { c.lineTo(x, y); px = x; py = y; }
        }
      }
      c.stroke();
    };
    strokes(this.borders, "#34455F", 1);
    strokes(this.coast, "#5B7597", 1.1);
    if (this.air && this.k > 45) {
      c.font = "11px 'Barlow Semi Condensed', sans-serif";
      for (const [icao, , , lat, lon, big] of this.air) {
        if ((!big && this.k < 120) || lat > top || lat < bottom) continue;
        const [x, y] = this.xy(lat, lon);
        if (x < -20 || x > this.w + 20) continue;
        c.strokeStyle = "#6C82A0"; c.lineWidth = 1; c.strokeRect(x - 2.5, y - 2.5, 5, 5);
        c.fillStyle = "#7F93AF"; c.fillText(icao, x + 6, y + 4);
      }
    }
  }
  // Helpers for drawing on top.
  path(c, pts, close) { // pts [[lat, lon]…]; splits where the line leaves one edge of the world
    let last = null;
    for (const [lat, lon] of pts) {
      const [x, y] = this.xy(lat, lon);
      if (last === null || Math.abs(x - last) > this.k * 180) c.moveTo(x, y); else c.lineTo(x, y);
      last = x;
    }
    if (close) c.closePath();
  }
  text(c, s, x, y, color) {
    c.lineWidth = 3; c.lineJoin = "round"; c.strokeStyle = "#0E1623"; c.strokeText(s, x, y);
    c.fillStyle = color || "#E7E1D3"; c.fillText(s, x, y);
  }
  night(c, sun) { // shade the half of the earth the sun does not reach
    if (!sun) return;
    const t = Math.tan((Math.abs(sun.lat) < 0.05 ? 0.05 : sun.lat) * RAD), dark = sun.lat > 0 ? this.h + 5 : -5;
    c.beginPath();
    c.moveTo(0, dark);
    for (let x = 0; x <= this.w; x += 4) {
      const lon = (x - this.w / 2) / this.k + this.cx;
      const lat = Math.atan(-Math.cos((lon - sun.lon) * RAD) / t) / RAD;
      c.lineTo(x, this.h / 2 + (this.y(lat) - this.cy) * this.k);
    }
    c.lineTo(this.w, dark);
    c.closePath();
    c.fillStyle = "rgba(2,5,12,0.52)"; c.fill();
  }
  events() {
    const c = this.canvas, pos = (e) => { const r = c.getBoundingClientRect(); return [e.clientX - r.left, e.clientY - r.top]; };
    let moved = 0;
    c.addEventListener("pointerdown", (e) => { c.setPointerCapture(e.pointerId); this.pointers.set(e.pointerId, pos(e)); moved = 0; });
    c.addEventListener("pointermove", (e) => {
      const p = pos(e), old = this.pointers.get(e.pointerId);
      if (!old) { this.hover(p); return; }
      const others = [...this.pointers].filter(([id]) => id !== e.pointerId);
      if (others.length) {
        const q = others[0][1], a = Math.hypot(old[0] - q[0], old[1] - q[1]), b = Math.hypot(p[0] - q[0], p[1] - q[1]);
        if (a > 10) this.zoom(b / a, (p[0] + q[0]) / 2, (p[1] + q[1]) / 2);
      } else { this.cx -= (p[0] - old[0]) / this.k; this.cy -= (p[1] - old[1]) / this.k; this.moved(); }
      moved += Math.abs(p[0] - old[0]) + Math.abs(p[1] - old[1]);
      this.pointers.set(e.pointerId, p);
    });
    const up = (e) => {
      if (this.pointers.delete(e.pointerId) && e.type === "pointerup" && moved < 6 && this.o.pick) this.o.pick(this.hit(pos(e), 18), this.at(...pos(e)));
    };
    c.addEventListener("pointerup", up);
    c.addEventListener("pointercancel", up);
    c.addEventListener("pointerleave", () => { this.tip.hidden = true; });
    c.addEventListener("wheel", (e) => { e.preventDefault(); this.zoom(Math.exp(-Math.max(-120, Math.min(120, e.deltaY)) / 320), ...pos(e)); }, { passive: false });
    c.addEventListener("keydown", (e) => {
      const s = 60 / this.k, m = { ArrowLeft: [-s, 0], ArrowRight: [s, 0], ArrowUp: [0, -s], ArrowDown: [0, s] }[e.key];
      if (m) { this.cx += m[0]; this.cy += m[1]; this.moved(); } else if (e.key === "+" || e.key === "=") this.zoom(1.5); else if (e.key === "-") this.zoom(1 / 1.5); else return;
      e.preventDefault();
    });
  }
  hit([x, y], r) {
    let best = null, d = r;
    for (const t of this.hits) { const q = Math.hypot(t.x - x, t.y - y); if (q < d) { d = q; best = t; } }
    return best;
  }
  hover(p) {
    const t = this.hit(p, 14);
    this.canvas.style.cursor = t ? "pointer" : "grab";
    this.tip.hidden = !t;
    if (!t) return;
    this.tip.textContent = t.label;
    this.tip.style.left = Math.min(this.w - 170, Math.max(4, t.x + 12)) + "px";
    this.tip.style.top = Math.max(4, t.y - 34) + "px";
  }
}

export function drawStation(c, map, st) {
  const [x, y] = map.xy(st.lat, st.lon);
  c.strokeStyle = "#FFB44C"; c.lineWidth = 2;
  c.beginPath(); c.arc(x, y, 5, 0, 7); c.moveTo(x - 9, y); c.lineTo(x + 9, y); c.moveTo(x, y - 9); c.lineTo(x, y + 9); c.stroke();
}
