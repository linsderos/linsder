// Draws the dial and lets people tune it. Without this script all signals are simply listed.
const dial = document.getElementById("dial"), signals = document.querySelector(".signals");
const marks = [...dial.querySelectorAll(".mark")], NS = "http://www.w3.org/2000/svg";

for (const band of dial.querySelectorAll(".band")) {
  const { from, to, step, label } = band.dataset, scale = band.querySelector(".scale"), svg = document.createElementNS(NS, "svg");
  const at = (mhz) => (mhz - from) / (to - from) * 100;
  svg.setAttribute("aria-hidden", "true");
  for (let f = +from, i = 0; f <= +to + 1e-6; f += +step, i++) {
    const big = i % (label * (step < 1 ? 2 : 1)) === 0, line = document.createElementNS(NS, "line");
    line.setAttribute("x1", at(f) + "%"); line.setAttribute("x2", at(f) + "%");
    line.setAttribute("y1", big ? 40 : 46); line.setAttribute("y2", 54);
    if (big) line.classList.add("long");
    svg.append(line);
    if (big) {
      const t = document.createElementNS(NS, "text");
      t.setAttribute("x", at(f) + "%"); t.setAttribute("y", 74); t.textContent = f;
      svg.append(t);
    }
  }
  scale.prepend(svg);
  for (const m of band.querySelectorAll(".mark")) m.style.setProperty("--x", at(m.dataset.mhz) + "%");
}

const needle = document.createElement("div");
needle.className = "needle";
dial.append(needle);
let tuned;
function place() {
  const m = tuned.getBoundingClientRect(), d = dial.getBoundingClientRect();
  dial.style.setProperty("--at", m.left + m.width / 2 - d.left + "px");
}
function tune(mark, byHand) {
  tuned = mark;
  for (const m of marks) if (m === mark) m.setAttribute("aria-current", "true"); else m.removeAttribute("aria-current");
  for (const a of signals.children) a.classList.toggle("on", "#" + a.id === mark.hash);
  dial.classList.toggle("moving", !!byHand);
  place();
}
signals.classList.add("tuned");
const wanted = () => marks.find((m) => m.hash === location.hash);
tune(wanted() || marks.find((m) => m.hash === "#aircraft"));
for (const m of marks) {
  m.addEventListener("click", (e) => { e.preventDefault(); history.replaceState(null, "", m.hash); tune(m, true); });
  m.addEventListener("keydown", (e) => {
    const way = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 }[e.key];
    if (!way) return;
    e.preventDefault();
    const next = marks[(marks.indexOf(m) + way + marks.length) % marks.length];
    next.focus(); tune(next, true);
  });
}
addEventListener("resize", () => { dial.classList.remove("moving"); place(); });
addEventListener("hashchange", () => { if (wanted()) tune(wanted(), true); });
document.fonts.ready.then(place);

for (const b of document.querySelectorAll(".copy")) b.addEventListener("click", async () => {
  try { await navigator.clipboard.writeText(b.dataset.sum); b.textContent = "Copied"; } catch (_) { b.textContent = "Not allowed"; }
  setTimeout(() => { b.textContent = "Copy"; }, 2000);
});
