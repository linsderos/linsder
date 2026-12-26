// Receiver control and every setting.
import { S, $, h, fill, add, on, emit, api, post, head, panel, action, tag, busy, modeName, MODES, toast, ask, span, now, num, toGrid, fromGrid, stamp, link } from "./core.js";

let gate, wrap, modes, form, logs, tun, pw, about;
const PATROL = ["ft8", "js8", "sat_aprs", "aprs", "acars", "adsb"];

function drawModes() {
  if (S.view !== "settings" || !modes || !S.status) return;
  const r = S.status.radio, one = (id, label, why, off) => {
    const b = h("button", { type: "button", class: "mode-btn" + (r.requested === id ? " active" : ""), disabled: off, "aria-pressed": r.requested === id ? "true" : "false" }, h("strong", null, label), h("span", { class: "mode-why" }, why));
    b.addEventListener("click", async () => { try { S.status.radio = await post("/api/mode", { mode: id }); emit("radio"); toast("Switched to " + modeName(id)); } catch (e) { toast(e.message, true); } });
    return b;
  };
  fill(modes, one("auto", "Auto patrol", "Changes mode by itself and records satellite passes"), (r.modes || []).filter((m) => m.id !== "timesig").map((m) => one(m.id, m.label, m.available ? (r.mode === m.id ? "Running now" : "Ready") : m.reason || "Not available", !m.available)));
}
function drawTunnel() {
  if (!tun || !S.status) return;
  const t = S.status.tunnel;
  fill(tun, t.mode === "disabled" ? tag("none", "Off") : t.connected ? tag("good", "Connected") : t.error ? tag("bad", t.error) : t.running ? tag("fair", "Connecting") : tag("warn", "Not running"),
    t.url && h("strong", null, t.url), t.url && tag(t.permanent ? "good" : "warn", t.permanent ? "Permanent address" : "Changes at every restart"), t.since && h("span", { class: "muted" }, "since " + stamp(t.since)),
    t.url && h("button", { type: "button", class: "btn btn-small", onclick: () => navigator.clipboard ? navigator.clipboard.writeText(t.url).then(() => toast("Address copied")) : toast(t.url) }, "Copy address"),
    action("Restart connection", "Restarting…", async () => { await post("/api/tunnel/restart"); toast("Restarting the connection"); }));
}

const F = (name, label, input, note, cls) => h("label", { class: "field " + (cls || "") }, h("span", null, label), Object.assign(input, { name }), note && h("small", { class: "muted" }, note));
const text = (o) => h("input", { type: "text", ...o }), number = (o) => h("input", { type: "number", ...o });
const select = (list) => h("select", null, list.map(([v, t]) => h("option", { value: v }, t)));
const check = (name, label) => h("label", { class: "check-item full" }, h("input", { type: "checkbox", name }), h("span", null, label));

function buildForm() {
  const zones = h("datalist", { id: "zones" }, (Intl.supportedValuesOf ? Intl.supportedValuesOf("timeZone") : []).concat("UTC").map((z) => h("option", { value: z })));
  form = h("form", { onsubmit: save, autocomplete: "off" },
    h("fieldset", { class: "panel form-grid" }, h("legend", null, "Station"), F("name", "Station name", text({ required: true })), F("callsign", "Callsign", text()), F("lat", "Latitude", number({ step: "0.000001", min: -90, max: 90, required: true })), F("lon", "Longitude", number({ step: "0.000001", min: -180, max: 180, required: true })), F("grid", "Grid square", text({ onchange: (e) => { const p = fromGrid(e.target.value); if (p && !form.elements.lat.value) { form.elements.lat.value = p.lat; form.elements.lon.value = p.lon; } } }), "Passes, distances and sun times use the position above")),
    h("fieldset", { class: "panel form-grid" }, h("legend", null, "Receiver"),
      F("hf_band", "HF band for FT8 and JS8", select(["80m", "40m", "30m", "20m", "15m", "10m"].map((b) => [b, b.replace("m", " m")]))), F("gain", "Gain", text({ placeholder: "auto" }), "auto, or 0 to 49.6 dB"), F("ppm", "Frequency correction, ppm", number({ min: -200, max: 200 }), "The radio clock page can measure this"),
      F("patrol_dwell_sec", "Seconds per patrol step", number({ min: 30, max: 3600 })), F("aprs_freq_mhz", "APRS frequency, MHz", number({ step: "0.001" })), F("acars", "ACARS channels, MHz", text(), "Up to about 2 MHz apart", "wide"),
      h("div", { class: "field full" }, h("span", null, "Patrol steps"), h("div", { class: "check-row" }, PATROL.map((m) => h("label", { class: "check-item" }, h("input", { type: "checkbox", name: "patrol", value: m }), MODES[m])))),
      check("bias_tee", "Power an antenna amplifier through the cable (bias tee, 4.5 V). Leave off unless you have one.")),
    h("fieldset", { class: "panel form-grid" }, h("legend", null, "Satellites"),
      check("sat_scheduler_enabled", "Leave the patrol for chosen satellite passes"), F("sat_min_elevation", "Weather satellites: at least this high, degrees", number({ min: 0, max: 89 })), F("iss_min_elevation", "Packet satellites: at least this high, degrees", number({ min: 0, max: 89 })),
      F("satdump_method", "Weather pictures", select([["offline", "Record, then decode (best)"], ["live", "Decode during the pass"]])), F("tle_hours", "Look for new orbits every, hours", number({ min: 2, max: 168 }), "The source changes every 2 hours at most"), h("p", { class: "muted full" }, "Choose which satellites to record on the Satellites page.")),
    h("fieldset", { class: "panel form-grid" }, h("legend", null, "Time and space weather"), F("zone", "Local time zone", text({ list: "zones", required: true })), zones, F("radio_station", "Radio clock station", select([])), F("space_weather_min", "Space weather every, minutes", number({ min: 0, max: 1440 }), "0 turns it off"), F("ntp", "Atomic clocks to compare with", h("textarea", { rows: 5, spellcheck: "false" }), "One server per line, at most 8", "wide")),
    h("fieldset", { class: "panel form-grid" }, h("legend", null, "Radiofax & HF data"),
      check("rfax_auto", "Auto-capture scheduled HF WEFAX weather charts (uses HF band conditions & radio clock)"),
      check("rfax_wav", "Save 12 kHz WAV audio alongside WEFAX charts (for external fldigi decoding)"),
      check("rfax_yield", "Always yield HF captures to upcoming satellite passes"),
      check("rfax_clk", "Verify schedule time with the shortwave radio clock when NTP is absent"),
      F("rfax_ioc", "Default WEFAX IOC", select([["576", "576 (standard weather charts)"], ["288", "288 (compact / satellite)"]])),
      F("rfax_lpm", "Default scan speed", select([["120", "120 LPM"], ["60", "60 LPM"], ["90", "90 LPM"], ["240", "240 LPM"]])),
      F("rfax_mb", "Radiofax archive cap, MB", number({ min: 50, max: 20000 }), "Oldest charts pruned automatically"),
      check("bul_auto", "Auto-capture scheduled NAVTEX / RTTY text bulletins"),
      check("bul_navtex", "Enable NAVTEX (SITOR-B/FEC)"),
      F("bul_navtex_khz", "NAVTEX frequency, kHz", number({ step: "0.5", min: 50, max: 30000 }), "518 kHz intl · 4209.5 kHz tropical"),
      check("bul_rtty", "Enable RTTY weather bulletins"),
      check("bul_cw", "Enable CW (Morse) decoder"),
      check("bul_pkt", "Enable passive 300-baud HF packet (Dire Wolf)"),
      check("grib_auto", "Auto-fetch regional NOAA GFS GRIB2 wind/pressure when online"),
      F("grib_hours", "NOAA GFS interval, hours", number({ min: 3, max: 168 })),
      F("grib_mb", "GRIB vault cap, MB", number({ min: 20, max: 20000 })),
      check("prop_enabled", "Enable read-only propagation reports (PSK Reporter / WSPRnet / RBN)"),
      F("prop_call", "Propagation callsign override", text({ placeholder: "Optional; defaults to station call/grid" })),
      F("prop_poll", "Propagation poll, minutes", number({ min: 5, max: 1440 })),
      h("div", { class: "field full" }, h("span", null, "Propagation sources"), h("div", { class: "check-row" }, [["pskreporter", "PSK Reporter"], ["wsprnet", "WSPRnet"], ["rbn", "Reverse Beacon Network"]].map(([id, lbl]) => h("label", { class: "check-item" }, h("input", { type: "checkbox", name: "prop_src", value: id }), lbl)))),
      check("prop_upload", "Allow spot uploading (requires valid station callsign; sends heard spots externally)")),
    h("fieldset", { class: "panel form-grid" }, h("legend", null, "Remote access"), tun = h("div", { class: "orbit-bar full" }), F("tunnel_mode", "Address", select([["token", "Permanent address"], ["quick", "Temporary address, new at each start"], ["disabled", "Home network only"]])), F("tunnel_domain", "Address name", text({ placeholder: "radio.example.com" })), F("tunnel_token", "Tunnel token", h("input", { type: "password", autocomplete: "off", placeholder: "Leave empty to keep the saved one" }), "", "wide"),
      check("public_showcase", "Let anyone with the address watch without a password. Settings stay locked.")),
    h("div", { class: "save-bar" }, h("button", { type: "submit", class: "btn btn-primary" }, "Save settings")));
  return form;
}
async function loadForm() {
  const [cfg, clk] = await Promise.all([api("/api/config"), api("/api/clock")]);
  S.config = cfg;
  const e = form.elements, put = (o, names) => names.forEach((n) => { if (e[n].type === "checkbox") e[n].checked = !!o[n]; else e[n].value = o[n] ?? ""; });
  put(cfg.station, ["name", "callsign", "grid", "lat", "lon"]);
  put(cfg.sdr, ["hf_band", "gain", "ppm", "patrol_dwell_sec", "aprs_freq_mhz", "bias_tee", "sat_scheduler_enabled", "sat_min_elevation", "iss_min_elevation", "satdump_method"]);
  put(cfg.feeds, ["tle_hours", "space_weather_min"]);
  put(cfg.security, ["public_showcase"]);
  e.acars.value = (cfg.sdr.acars_freqs_mhz || []).join(", ");
  form.querySelectorAll("[name=patrol]").forEach((c) => { c.checked = cfg.sdr.patrol_modes.includes(c.value); });
  if (cfg.radiofax) {
    e.rfax_auto.checked = !!cfg.radiofax.auto_capture;
    e.rfax_wav.checked = !!cfg.radiofax.save_wav;
    e.rfax_yield.checked = !!cfg.radiofax.yield_to_sats;
    e.rfax_clk.checked = !!cfg.radiofax.clock_check;
    e.rfax_ioc.value = String(cfg.radiofax.default_ioc || 576);
    e.rfax_lpm.value = String(cfg.radiofax.default_lpm || 120);
    e.rfax_mb.value = String(cfg.radiofax.max_storage_mb || 500);
  }
  if (cfg.bulletins) {
    e.bul_auto.checked = !!cfg.bulletins.auto_capture;
    e.bul_navtex.checked = !!cfg.bulletins.navtex_enabled;
    e.bul_navtex_khz.value = String(cfg.bulletins.navtex_freq_khz || 518);
    e.bul_rtty.checked = !!cfg.bulletins.rtty_enabled;
    e.bul_cw.checked = !!cfg.bulletins.cw_enabled;
    e.bul_pkt.checked = !!cfg.bulletins.hf_packet_enabled;
  }
  if (cfg.grib) {
    e.grib_auto.checked = !!cfg.grib.auto_fetch_gfs;
    e.grib_hours.value = String(cfg.grib.fetch_hours || 6);
    e.grib_mb.value = String(cfg.grib.max_storage_mb || 250);
  }
  if (cfg.prop) {
    e.prop_enabled.checked = !!cfg.prop.enabled;
    e.prop_call.value = cfg.prop.callsign || "";
    e.prop_poll.value = String(cfg.prop.poll_min || 15);
    e.prop_upload.checked = !!cfg.prop.upload_enabled;
    const srcs = cfg.prop.sources || [];
    form.querySelectorAll("[name=prop_src]").forEach((c) => { c.checked = srcs.includes(c.value); });
  }
  fill(e.radio_station, clk.stations.map((s) => h("option", { value: s.id }, `${s.name}, ${s.freq_mhz} MHz`)));
  e.radio_station.value = cfg.time.radio_station; e.zone.value = cfg.time.zone; e.ntp.value = cfg.time.ntp_servers.join("\n");
  e.tunnel_mode.value = cfg.tunnel.mode; e.tunnel_domain.value = cfg.tunnel.custom_domain || ""; e.tunnel_token.value = "";
}
async function save(ev) {
  ev.preventDefault();
  const e = form.elements, n = (k) => Number(e[k].value), old = S.config, btn = form.querySelector("[type=submit]");
  const next = {
    station: { name: e.name.value.trim(), callsign: e.callsign.value.trim(), grid: e.grid.value.trim() || toGrid(n("lat"), n("lon")), lat: n("lat"), lon: n("lon") },
    sdr: { hf_band: e.hf_band.value, gain: e.gain.value.trim() || "auto", ppm: n("ppm"), patrol_dwell_sec: n("patrol_dwell_sec"), aprs_freq_mhz: n("aprs_freq_mhz"), acars_freqs_mhz: e.acars.value.split(/[\s,;]+/).filter(Boolean), satdump_method: e.satdump_method.value, sat_min_elevation: n("sat_min_elevation"), iss_min_elevation: n("iss_min_elevation"), bias_tee: e.bias_tee.checked, sat_scheduler_enabled: e.sat_scheduler_enabled.checked, patrol_modes: [...form.querySelectorAll("[name=patrol]:checked")].map((c) => c.value) },
    feeds: { tle_hours: n("tle_hours"), space_weather_min: n("space_weather_min") }, security: { public_showcase: e.public_showcase.checked },
    time: { zone: e.zone.value.trim(), radio_station: e.radio_station.value, ntp_servers: e.ntp.value.split(/\s+/).filter(Boolean) },
    tunnel: { mode: e.tunnel_mode.value, custom_domain: e.tunnel_domain.value.trim() },
    radiofax: { auto_capture: e.rfax_auto.checked, save_wav: e.rfax_wav.checked, yield_to_sats: e.rfax_yield.checked, clock_check: e.rfax_clk.checked, default_ioc: n("rfax_ioc"), default_lpm: n("rfax_lpm"), max_storage_mb: n("rfax_mb") },
    bulletins: { auto_capture: e.bul_auto.checked, navtex_enabled: e.bul_navtex.checked, navtex_freq_khz: n("bul_navtex_khz"), rtty_enabled: e.bul_rtty.checked, cw_enabled: e.bul_cw.checked, hf_packet_enabled: e.bul_pkt.checked },
    grib: { auto_fetch_gfs: e.grib_auto.checked, fetch_hours: n("grib_hours"), max_storage_mb: n("grib_mb") },
    prop: { enabled: e.prop_enabled.checked, callsign: e.prop_call.value.trim(), poll_min: n("prop_poll"), upload_enabled: e.prop_upload.checked, sources: [...form.querySelectorAll("[name=prop_src]:checked")].map((c) => c.value) }
  };
  if (e.tunnel_token.value.trim()) next.tunnel.token = e.tunnel_token.value.trim();
  // Send only what changed: touching the receiver or the tunnel restarts them.
  const body = {};
  for (const [part, vals] of Object.entries(next)) for (const [k, v] of Object.entries(vals)) if (JSON.stringify(v) !== JSON.stringify(old[part][k] ?? "")) (body[part] ||= {})[k] = v;
  if (!Object.keys(body).length) { toast("Nothing was changed"); return; }
  const go = async () => {
    btn.disabled = true;
    try { S.config = await api("/api/config", { method: "PUT", body }); S.zone = S.config.time.zone; toast("Settings saved"); emit("reload"); await loadForm(); } catch (x) { toast(x.message, true); }
    btn.disabled = false;
  };
  const remote = !/^(localhost|[\d.]+|.*\.local)$/.test(location.hostname);
  if (body.tunnel && remote) ask("Change remote access?", "You are using this connection right now. If the new setting does not work, you can only repair it from home.", "Change it", go); else go();
}
async function loadLogs() { const d = await api("/api/logs"); logs.textContent = d.lines.join("\n") || "Empty"; logs.scrollTop = logs.scrollHeight; }

function drawVersion() {
  const v = S.authed && S.status && S.status.version;
  if (about) fill(about, v && ["Linsder " + v + ". ", link("https://github.com/linsderos/linsder/releases", "All versions")]);
}
function gateState() {
  if (!gate) return;
  drawVersion();
  gate.hidden = S.authed; wrap.hidden = !S.authed;
  if (S.authed && S.view === "settings") { drawModes(); drawTunnel(); loadForm().catch((e) => toast(e.message, true)); loadLogs().catch(() => { }); }
}
export const settings = {
  id: "settings", label: "Settings",
  build(root) {
    modes = h("div", { class: "mode-grid" }); logs = h("pre", { class: "logs-box" });
    pw = h("form", { class: "panel form-grid", id: "password-panel", onsubmit: async (e) => { e.preventDefault(); const f = pw.elements; try { await post("/api/password", { current: f.current.value, new: f.fresh.value, ssh: f.ssh.checked }); pw.reset(); S.defaultPw = false; emit("auth"); toast("Password changed. Other devices have to sign in again."); } catch (x) { toast(x.message, true); } } },
      h("h2", { class: "full" }, "Password"), F("current", "Current password", h("input", { type: "password", required: true, autocomplete: "current-password" })), F("fresh", "New password, at least 8 characters", h("input", { type: "password", required: true, minlength: 8, autocomplete: "new-password" })), check("ssh", "Change the SSH and console password to the same one"), h("div", { class: "form-actions" }, h("button", { type: "submit", class: "btn btn-primary" }, "Change password")));
    gate = h("div", { class: "empty-state" }, h("p", null, "Sign in to control the receiver and change settings."), h("button", { type: "button", class: "btn btn-primary", onclick: () => emit("signin") }, "Sign in"));
    wrap = h("div", null, panel("Mode", null, modes), buildForm(), pw, panel("Receiver log", action("Refresh", "Loading…", loadLogs), logs));
    about = h("span"); drawVersion();
    add(root, [head("Settings", about), gate, wrap]);
  },
  show: gateState
};
on("auth", gateState); on("status", () => { if (S.view === "settings") { drawModes(); drawTunnel(); drawVersion(); } }); on("radio", drawModes);
