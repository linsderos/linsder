// The first visit: where the station is, its region and the owner's own password.
import { S, $, h, fill, emit, api, post, toast, station, located, toGrid } from "./core.js";
import { airports } from "./map.js";
import { findPlace } from "./tools.js";

// Packet and aircraft text use other channels in other parts of the world.
const REGIONS = [
  ["eu", "Europe, Africa, Russia, Middle East", 144.8, ["131.525", "131.725", "131.825", "131.450"]],
  ["na", "North America", 144.39, ["130.025", "131.125", "131.550"]],
  ["br", "Brazil", 145.57, ["131.550", "131.725"]],
  ["cn", "China", 144.64, ["131.450", "131.550"]],
  ["jp", "Japan", 144.66, ["131.250", "131.450", "131.950"]],
  ["au", "Australia", 145.175, ["131.550", "131.450"]],
  ["nz", "New Zealand", 144.575, ["131.550", "131.450"]]
];
function guess(zone) {
  if (/^(Australia)/.test(zone)) return "au";
  if (/^Pacific\/(Auckland|Chatham)/.test(zone)) return "nz";
  if (/^Asia\/(Tokyo)/.test(zone)) return "jp";
  if (/^Asia\/(Shanghai|Urumqi|Hong_Kong|Macau)/.test(zone)) return "cn";
  if (/^America\/(Sao_Paulo|Bahia|Fortaleza|Recife|Belem|Manaus|Cuiaba|Campo_Grande|Maceio|Araguaina|Porto_Velho|Boa_Vista|Rio_Branco|Santarem|Noronha)/.test(zone)) return "br";
  return /^(America|US|Canada)\//.test(zone) ? "na" : "eu";
}

export const needsSetup = () => S.authed && S.status && (!located() || S.defaultPw);

export function openSetup() {
  const dlg = $("setup-dialog"), body = $("setup-body");
  if (dlg.open) return;
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  let air = [], spot = located() ? station() : null;
  const field = (label, input, note) => h("label", { class: "field" }, h("span", null, label), input, note && h("small", { class: "muted" }, note));
  const told = h("p", { class: "muted", "aria-live": "polite" }), names = h("datalist", { id: "setup-places" });
  const where = h("input", { type: "text", list: "setup-places", spellcheck: "false", autocomplete: "off", placeholder: "IO91, 51.5 -0.1, or an airport near you" });
  const look = () => {
    const v = where.value.trim();
    spot = v ? findPlace(v, air) : located() ? station() : null;
    fill(told, spot ? `Grid square ${toGrid(spot.lat, spot.lon)}, ${spot.lat.toFixed(3)}, ${spot.lon.toFixed(3)}${spot.name ? ", " + spot.name : ""}` : v ? "Not found yet. Type a grid square, two numbers, or an airport." : "Used for satellite passes, distances and sun times. It stays on this station.");
    const q = v.toLowerCase();
    fill(names, q.length > 1 && air.filter((a) => a[2].toLowerCase().includes(q) || a[1].toLowerCase() === q).sort((a, b) => b[5] - a[5]).slice(0, 8).map((a) => h("option", { value: a[2] }, a[0])));
  };
  where.addEventListener("input", look);
  airports().then((a) => { air = a; look(); }).catch(() => { });
  look();
  const name = h("input", { type: "text", value: station().name || "", maxlength: 60 }), call = h("input", { type: "text", value: station().callsign || "", maxlength: 12, autocapitalize: "characters" });
  const region = h("select", null, REGIONS.map((r) => h("option", { value: r[0] }, r[1])));
  region.value = guess(zone);
  const old = h("input", { type: "password", autocomplete: "current-password", value: S.entered || "" });
  const fresh = h("input", { type: "password", minlength: 8, autocomplete: "new-password" }), ssh = h("input", { type: "checkbox", checked: true });
  const err = h("p", { class: "form-error", role: "alert", hidden: true }), ok = h("button", { type: "submit", class: "btn btn-primary" }, "Save");
  const fail = (t) => { err.textContent = t; err.hidden = false; };
  fill(body, h("form", {
    onsubmit: async (e) => {
      e.preventDefault(); err.hidden = true;
      if (!spot) { fail("Please enter where the station is."); where.focus(); return; }
      if (S.defaultPw && fresh.value.length < 8) { fail("The new password needs at least 8 characters."); fresh.focus(); return; }
      ok.disabled = true;
      try {
        const r = REGIONS.find((x) => x[0] === region.value);
        S.config = await api("/api/config", {
          method: "PUT", body: {
            station: { name: name.value.trim() || "Ground station", callsign: call.value.trim().toUpperCase(), lat: +spot.lat.toFixed(5), lon: +spot.lon.toFixed(5), grid: toGrid(spot.lat, spot.lon) },
            sdr: { aprs_freq_mhz: r[2], acars_freqs_mhz: r[3] }, time: { zone }
          }
        });
        S.zone = zone;
        if (S.defaultPw) { await post("/api/password", { current: old.value, new: fresh.value, ssh: ssh.checked }); S.defaultPw = false; S.entered = ""; }
        if (S.status) S.status.station = S.config.station;
        dlg.close(); toast("The station is ready"); emit("auth"); emit("status"); emit("reload");
      } catch (x) { fail(x.message); }
      ok.disabled = false;
    }
  },
    field("Where is the station?", where), names, told,
    h("div", { class: "form-grid" }, field("Station name", name), field("Callsign, if you have one", call), field("Region", region, "Sets the packet radio and aircraft text channels")),
    S.defaultPw && h("div", { class: "form-grid" }, !S.entered && field("Current password", old), field("Choose a password, at least 8 characters", fresh), h("label", { class: "check-item full" }, ssh, "Use it for SSH as well")),
    err, h("div", { class: "modal-actions" }, h("button", { type: "button", class: "btn btn-quiet", onclick: () => dlg.close() }, "Later"), ok)));
  dlg.showModal();
}
