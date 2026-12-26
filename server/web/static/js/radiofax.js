// HF Radiofax (WEFAX), NAVTEX/RTTY/CW bulletins, unified broadcast schedule, and Winlink/GRIB vault.
import { S, $, h, fill, add, on, emit, api, apiForm, post, head, panel, chips, action, tag, empty, badge, stamp, hm, num, toast, ask, span, now } from "./core.js";

let tab = "charts", rfax = null, bul = null, gr = null;
let bMode = "all", bQuery = "", bodyBox, tabRow;
let imgVer = 0;

const fmtBytes = (b) => b >= 1e9 ? num(b / 1e9, 2) + " GB" : b >= 1e6 ? num(b / 1e6, 1) + " MB" : b >= 1e3 ? num(b / 1e3, 0) + " KB" : (b || 0) + " B";

async function loadAll() {
  const [r, b, g] = await Promise.all([
    api("/api/radiofax").catch(() => null),
    api("/api/bulletins?mode=" + encodeURIComponent(bMode) + "&q=" + encodeURIComponent(bQuery)).catch(() => null),
    api("/api/grib").catch(() => null),
  ]);
  if (r) rfax = r;
  if (b) bul = b;
  if (g) gr = g;
  draw();
}

function openChartModal(ch) {
  let slant = ch.params.slant_ppm || 0;
  let shift = ch.params.shift_pct || 0;
  let ioc = ch.params.ioc || 576;
  let lpm = ch.params.lpm || 120;
  let contrast = ch.params.contrast || 1.0;
  let invert = !!ch.params.invert;

  const img = h("img", { class: "sat-full-img", alt: "WEFAX chart from " + ch.station, src: ch.image_url + "?v=" + imgVer });
  const slantLbl = h("span", { class: "num" }, num(slant, 0) + " ppm");
  const shiftLbl = h("span", { class: "num" }, num(shift, 1) + "%");
  const conLbl = h("span", { class: "num" }, num(contrast, 2) + "×");

  const slantIn = h("input", { type: "range", min: -1000, max: 1000, step: 5, value: slant, oninput: (e) => { slant = +e.target.value; slantLbl.textContent = num(slant, 0) + " ppm"; } });
  const shiftIn = h("input", { type: "range", min: 0, max: 100, step: 0.5, value: shift, oninput: (e) => { shift = +e.target.value; shiftLbl.textContent = num(shift, 1) + "%"; } });
  const conIn = h("input", { type: "range", min: 0.5, max: 2.5, step: 0.05, value: contrast, oninput: (e) => { contrast = +e.target.value; conLbl.textContent = num(contrast, 2) + "×"; } });
  const iocSel = h("select", { onchange: (e) => { ioc = +e.target.value; } }, [576, 288].map((v) => h("option", { value: String(v), selected: v === ioc }, "IOC " + v)));
  const lpmSel = h("select", { onchange: (e) => { lpm = +e.target.value; } }, [60, 90, 120, 240].map((v) => h("option", { value: String(v), selected: v === lpm }, v + " LPM")));
  const invCb = h("input", { type: "checkbox", checked: invert, onchange: (e) => { invert = e.target.checked; } });

  const controls = ch.has_raw ? h("div", { class: "fax-tune panel" },
    h("div", { class: "tune-grid" },
      h("label", { class: "field" }, h("span", null, "Slant correction ", slantLbl), slantIn),
      h("label", { class: "field" }, h("span", null, "Centering / phase ", shiftLbl), shiftIn),
      h("label", { class: "field" }, h("span", null, "Contrast ", conLbl), conIn),
      h("label", { class: "field" }, h("span", null, "IOC"), iocSel),
      h("label", { class: "field" }, h("span", null, "LPM"), lpmSel),
      h("label", { class: "check-item" }, invCb, "Invert image")),
    h("div", { class: "btn-row spacer-top" },
      action("Apply & save", "Rendering…", async () => {
        const updated = await post("/api/radiofax/" + encodeURIComponent(ch.id) + "/reprocess", {
          ioc, lpm, slant_ppm: slant, shift_pct: shift, invert, contrast
        });
        ch = updated;
        imgVer++;
        img.src = updated.image_url + "?v=" + imgVer;
        toast("Chart re-rendered");
        loadAll();
      }, "btn-primary"),
      h("a", { class: "btn btn-small", href: ch.image_url, download: ch.id + ".png" }, "Download PNG"),
      ch.audio_url && h("a", { class: "btn btn-small", href: ch.audio_url, download: ch.id + ".wav" }, "Download WAV (fldigi)"),
      S.authed && h("button", {
        type: "button", class: "btn btn-small btn-danger",
        onclick: () => ask("Delete chart?", "This permanently removes the chart, raw demod data, and optional WAV.", "Delete", async () => {
          try { await api("/api/radiofax/" + encodeURIComponent(ch.id), { method: "DELETE" }); $("sat-dialog").close(); toast("Chart deleted"); loadAll(); }
          catch (e) { toast(e.message, true); }
        })
      }, "Delete"))) : h("div", { class: "btn-row" },
    h("a", { class: "btn btn-small", href: ch.image_url, download: ch.id + ".png" }, "Download PNG"),
    ch.audio_url && h("a", { class: "btn btn-small", href: ch.audio_url, download: ch.id + ".wav" }, "Download WAV (fldigi)"));

  $("sat-dialog-title").textContent = ch.station + " · " + ch.freq_mhz.toFixed(4) + " MHz · " + stamp(ch.started_at);
  fill($("sat-dialog-body"), img, h("p", { class: "muted small" }, [ch.label, ch.width && `${ch.width}×${ch.height} px`, ch.snr_db && `SNR ${num(ch.snr_db, 1)} dB`, ch.freq_reason, ch.notes].filter(Boolean).join(" · ")), controls);
  $("sat-dialog").showModal();
}

function drawCharts() {
  if (!rfax) return empty("Loading radiofax…");
  const sts = rfax.stations || [];
  const p = rfax.progress || {};
  const stSel = h("select", { id: "rfax-st" }, sts.map((s) => h("option", { value: s.id }, `${s.name} (${s.callsign}, ${s.region})`)));
  const freqIn = h("input", { type: "number", step: "0.0001", min: "0.1", max: "30", placeholder: "Auto best MHz" });
  const iocSel = h("select", null, [576, 288].map((v) => h("option", { value: String(v), selected: v === (rfax.config.default_ioc || 576) }, "IOC " + v)));
  const lpmSel = h("select", null, [120, 60, 90, 240].map((v) => h("option", { value: String(v), selected: v === (rfax.config.default_lpm || 120) }, v + " LPM")));
  const minSel = h("select", null, [10, 15, 20, 30].map((v) => h("option", { value: String(v), selected: v === 15 }, v + " min")));
  const wavCb = h("input", { type: "checkbox", checked: !!rfax.config.save_wav });
  const forceCb = h("input", { type: "checkbox", checked: false });

  const usedMB = (rfax.storage_bytes || 0) / (1024 * 1024);
  const maxMB = rfax.max_mb || 500;
  const pct = Math.min(100, usedMB / maxMB * 100);

  const prog = p.active ? panel("Active capture", tag("live", p.state === "recording" ? "Recording" : "Waiting for start tone"),
    h("div", { class: "stats" },
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Station"), h("div", { class: "stat-value" }, p.station || "HF WEFAX")),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Frequency"), h("div", { class: "stat-value" }, (p.freq_mhz || 0).toFixed(4) + " MHz")),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Lines"), h("div", { class: "stat-value" }, num(p.lines))),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Mode"), h("div", { class: "stat-value" }, `IOC ${p.ioc} / ${p.lpm}`)),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Auto phase"), h("div", { class: "stat-value" }, num(p.shift_pct, 1) + "%")),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Signal SNR"), h("div", { class: "stat-value" }, num(p.snr_db, 1) + " dB"))),
    action("Stop capture", "Stopping…", async () => { await post("/api/radiofax/stop"); toast("Capture stopped"); setTimeout(loadAll, 500); }, "btn-danger")) : null;

  const ctrl = panel("Capture HF WEFAX chart", h("span", { class: "muted small" }, "C11 wefaxdecode · USB −1.9 kHz subcarrier"),
    h("div", { class: "form-grid" },
      h("label", { class: "field" }, h("span", null, "Station"), stSel),
      h("label", { class: "field" }, h("span", null, "Frequency MHz (blank = auto)"), freqIn),
      h("label", { class: "field" }, h("span", null, "Index of cooperation"), iocSel),
      h("label", { class: "field" }, h("span", null, "Scan rate"), lpmSel),
      h("label", { class: "field" }, h("span", null, "Max duration"), minSel),
      h("div", { class: "field" },
        h("label", { class: "check-item" }, wavCb, "Save WAV audio (for fldigi)"),
        h("label", { class: "check-item" }, forceCb, "Skip start tone (capture now)"))),
    h("div", { class: "btn-row spacer-top" },
      action("Capture now", "Starting…", async () => {
        await post("/api/radiofax/capture", {
          station_id: stSel.value, freq_mhz: +freqIn.value || 0,
          ioc: +iocSel.value, lpm: +lpmSel.value, minutes: +minSel.value,
          save_wav: wavCb.checked, force: forceCb.checked,
        });
        toast("Radiofax capture started");
        setTimeout(loadAll, 400);
      }, "btn-primary"),
      p.active && action("Stop", "Stopping…", async () => { await post("/api/radiofax/stop"); setTimeout(loadAll, 400); }, "btn-danger")));

  const storeBar = h("div", { class: "storage-inline" },
    h("span", { class: "muted small" }, `Chart archive: ${num(usedMB, 1)} MB / ${maxMB} MB (${num(pct)}%)`),
    h("div", { class: "meter-track" }, h("i", { class: pct > 85 ? "bad" : pct > 65 ? "warn" : "good", style: { width: pct + "%" } })));

  const list = rfax.charts || [];
  const cards = list.length ? h("div", { class: "pass-grid" }, list.map((ch) =>
    h("button", { type: "button", class: "sat-card", onclick: () => ch.image_url && openChartModal(ch) },
      ch.thumb_url || ch.image_url ? h("img", { src: (ch.thumb_url || ch.image_url) + "?v=" + imgVer, alt: "", loading: "lazy" })
        : h("div", { class: "no-img" }, ch.status === "waiting" ? "Waiting for start tone…" : ch.status === "recording" ? "Recording…" : "No image"),
      h("div", { class: "sat-card-body" },
        h("div", { class: "sat-card-title" }, ch.station),
        h("div", { class: "sat-card-sub" }, `${ch.freq_mhz.toFixed(4)} MHz · ${stamp(ch.started_at)}`),
        h("div", { class: "sat-card-sub" }, [ch.label, ch.width && `${ch.width}×${ch.height}`, ch.params && `IOC ${ch.params.ioc}/${ch.params.lpm}`, fmtBytes(ch.size_bytes)].filter(Boolean).join(" · ")),
        h("div", { class: "spacer-top" }, tag(ch.status === "decoded" ? "good" : ch.status === "failed" ? "bad" : "live", ch.status), ch.audio_url && " ", ch.audio_url && tag("fair", "WAV"))))))
    : empty("No radiofax charts saved yet. Wait for a scheduled broadcast or start a manual capture above.");

  return h("div", null, prog, ctrl, storeBar, cards);
}

function drawBulletins() {
  if (!bul) return empty("Loading bulletins…");
  const presets = bul.presets || [];
  const modeSel = h("select", null, [["navtex", "NAVTEX (SITOR-B)"], ["rtty", "RTTY (ITA2)"], ["cw", "CW (Morse)"]].map(([v, t]) => h("option", { value: v }, t)));
  const preSel = h("select", null, presets.map((p) => h("option", { value: p.id }, `${p.mode.toUpperCase()} · ${p.freq_mhz < 1 ? (p.freq_mhz * 1000).toFixed(0) + " kHz" : p.freq_mhz.toFixed(4) + " MHz"} · ${p.name}`)));
  const freqIn = h("input", { type: "number", step: "0.0001", min: "0.05", max: "30", value: "0.518" });
  const baudIn = h("select", null, ["50", "45.45", "75", "100"].map((v) => h("option", { value: v }, v + " baud")));
  const shiftIn = h("select", null, ["170", "450", "850"].map((v) => h("option", { value: v, selected: v === "450" }, v + " Hz shift")));
  const revCb = h("input", { type: "checkbox" });
  const wpmIn = h("input", { type: "number", min: "0", max: "40", value: "0" });
  const minSel = h("select", null, [5, 10, 20, 30, 60].map((v) => h("option", { value: String(v), selected: v === 10 }, v + " min")));
  const noteEl = h("p", { class: "muted small" }, "RTL-SDR Blog V4 covers 500 kHz – 24 MHz directly (518 kHz NAVTEX and HF RTTY work natively; 490 kHz / 147.3 kHz need an LF converter).");

  preSel.onchange = () => {
    const p = presets.find((x) => x.id === preSel.value);
    if (!p) return;
    modeSel.value = p.mode;
    freqIn.value = String(p.freq_mhz);
    if (p.baud) baudIn.value = String(p.baud);
    if (p.shift_hz) shiftIn.value = String(p.shift_hz);
    revCb.checked = !!p.reverse;
    if (p.note) noteEl.textContent = p.note;
  };

  const part = bul.partial || {};
  const liveBox = part.active ? panel("Live decoder stream", tag("live", (part.mode || "").toUpperCase() + " " + (part.freq_mhz || 0).toFixed(4) + " MHz"),
    h("pre", { class: "logs-box" }, (part.header ? "HEADER: " + part.header + "\n" : "") + (part.text || "Listening for sync / characters…")),
    action("Stop", "Stopping…", async () => { await post("/api/bulletins/stop"); setTimeout(loadAll, 400); }, "btn-danger")) : null;

  const ctrl = panel("Listen for text bulletins", h("span", { class: "muted small" }, "C11 navtexdecode · rttydecode · cwdecode"),
    h("div", { class: "form-grid" },
      h("label", { class: "field wide" }, h("span", null, "Station preset"), preSel),
      h("label", { class: "field" }, h("span", null, "Mode"), modeSel),
      h("label", { class: "field" }, h("span", null, "Frequency MHz"), freqIn),
      h("label", { class: "field" }, h("span", null, "RTTY baud"), baudIn),
      h("label", { class: "field" }, h("span", null, "Shift"), shiftIn),
      h("label", { class: "field" }, h("span", null, "CW WPM (0 = auto)"), wpmIn),
      h("label", { class: "field" }, h("span", null, "Duration"), minSel),
      h("label", { class: "check-item" }, revCb, "Reverse FSK polarity")),
    noteEl,
    h("div", { class: "btn-row" },
      action("Listen now", "Starting…", async () => {
        await post("/api/bulletins/listen", {
          mode: modeSel.value, freq_mhz: +freqIn.value, baud: +baudIn.value,
          shift_hz: +shiftIn.value, reverse: revCb.checked, wpm: +wpmIn.value, minutes: +minSel.value,
        });
        toast("Decoder started");
        setTimeout(loadAll, 400);
      }, "btn-primary"),
      part.active && action("Stop", "Stopping…", async () => { await post("/api/bulletins/stop"); setTimeout(loadAll, 400); }, "btn-danger")));

  const search = h("input", {
    type: "search", value: bQuery, placeholder: "Search warnings, gale, header…",
    onchange: (e) => { bQuery = e.target.value.trim(); loadAll(); },
  });
  const filterBar = h("div", { class: "filter-bar" },
    search,
    chips(() => [["all", "All"], ["navtex", "NAVTEX"], ["rtty", "RTTY"], ["cw", "CW"]], () => bMode, (v) => { bMode = v; loadAll(); }, "Bulletin mode"),
    h("a", { class: "btn btn-small", href: "/api/export/bulletins.csv?mode=" + encodeURIComponent(bMode) + "&q=" + encodeURIComponent(bQuery) }, "CSV"),
    h("a", { class: "btn btn-small", href: "/api/export/bulletins.txt?mode=" + encodeURIComponent(bMode) + "&q=" + encodeURIComponent(bQuery) }, "TXT"));

  const items = bul.bulletins || [];
  const cards = items.length ? h("div", { class: "acars-list" }, items.map((b) =>
    h("article", { class: "acars" + (b.alert ? " alert-card" : "") },
      h("div", { class: "acars-head" },
        badge(b.mode),
        b.alert && tag("warn", b.category || "Warning"),
        !b.alert && b.category && h("span", { class: "muted small" }, b.category),
        b.header && h("strong", null, b.header),
        b.label && h("span", { class: "muted" }, b.label),
        h("span", { class: "push muted small" }, `${b.freq_mhz < 1 ? (b.freq_mhz * 1000).toFixed(0) + " kHz" : b.freq_mhz.toFixed(4) + " MHz"} · ${stamp(b.timestamp)}`),
        S.authed && h("button", {
          type: "button", class: "btn btn-small btn-quiet",
          onclick: async () => { try { await api("/api/bulletins/" + encodeURIComponent(b.id), { method: "DELETE" }); loadAll(); } catch (e) { toast(e.message, true); } }
        }, "Delete")),
      h("pre", { class: "acars-text" }, b.text))))
    : empty("No saved bulletins yet. Start NAVTEX/RTTY/CW above or let the scheduler catch the next broadcast.");

  return h("div", null, liveBox, ctrl, h("div", { class: "view-head spacer-top" }, h("h2", null, "Saved bulletins"), filterBar), cards);
}

function drawSchedule() {
  if (!rfax || !rfax.schedule) return empty("Loading schedule…");
  const sch = rfax.schedule;
  const clkTag = sch.clock_source === "ntp" ? tag("good", "Clock synced via NTP")
    : sch.clock_source === "radio_clock" ? tag("fair", "Clock date OK (verify via Radio clock)")
      : tag("warn", "Clock unsynced (radio clock check queued)");
  const disabled = new Set((rfax.config && rfax.config.disabled_stations) || []);

  const toggleStation = async (id, checked) => {
    const next = new Set(disabled);
    if (checked) next.delete(id); else next.add(id);
    try {
      await api("/api/config", { method: "PUT", body: { radiofax: { disabled_stations: [...next] } } });
      toast("Schedule updated");
      loadAll();
    } catch (e) { toast(e.message, true); }
  };

  const rows = (sch.items || []).map((it) => h("tr", null,
    h("td", { class: "time-cell" }, stamp(it.start)),
    h("td", null, badge(it.kind)),
    h("td", null, h("strong", null, it.station), h("div", { class: "muted small" }, it.label)),
    h("td", { class: "num" }, it.freq_mhz < 1 ? (it.freq_mhz * 1000).toFixed(0) + " kHz" : it.freq_mhz.toFixed(4) + " MHz"),
    h("td", { class: "muted small" }, it.freq_reason || "–"),
    h("td", null, it.enabled ? tag("good", "Auto") : tag("none", "Off"))));

  return h("div", null,
    h("div", { class: "orbit-bar" }, clkTag,
      tag(sch.auto_capture ? "good" : "none", sch.auto_capture ? "Auto-capture ON" : "Auto-capture OFF"),
      h("span", { class: "muted small" }, "Best HF frequency is picked from NOAA space weather and day/night solar path. Yields to satellite passes."),
      action("Verify radio clock", "Starting…", async () => { await post("/api/clock/listen", { station: "rwm-9996", minutes: 4 }); toast("Tuning RWM radio clock for 4 minutes"); })),
    panel("Next 24 hours of HF broadcasts", null,
      h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" },
        h("thead", null, h("tr", null, h("th", null, "Start"), h("th", null, "Mode"), h("th", null, "Broadcast"), h("th", { class: "num" }, "Best freq"), h("th", null, "HF selection reason"), h("th", null, "State"))),
        h("tbody", null, rows.length ? rows : h("tr", null, h("td", { colspan: 6 }, "No scheduled items")))))),
    panel("Marine WEFAX station switches", h("span", { class: "muted small" }, "Nearest 2 enabled stations auto-record"),
      h("div", { class: "form-grid" }, (rfax.stations || []).map((st) =>
        h("label", { class: "check-item" },
          h("input", { type: "checkbox", checked: !disabled.has(st.id), onchange: (e) => toggleStation(st.id, e.target.checked) }),
          h("span", null, h("strong", null, st.name), " ", h("span", { class: "muted small" }, `${st.region} · ${st.freqs_mhz.map((f) => f.toFixed(3)).join(", ")} MHz`)))))));
}

function drawGrib() {
  if (!gr) return empty("Loading GRIB vault…");
  const fileIn = h("input", { type: "file", accept: ".grb,.grb2,.grib,.grib2,.txt,.eml" });
  const pktFreq = h("input", { type: "number", step: "0.001", value: "14.103" });
  const pktOn = S.status && S.status.radio && S.status.radio.mode === "hf_packet";

  const upload = panel("Upload GRIB / Winlink forecast", h("span", { class: "muted small" }, "Max 25 MB · .grb/.grb2/.grib/.grib2/.txt/.eml"),
    h("p", { class: "muted small" }, "RTL-SDR is receive-only: two-way VARA HF / PACTOR requests require a transmitter and external modem/software. Archive forecasts pulled externally here, or fetch a regional NOAA GFS wind/pressure subset below."),
    h("div", { class: "filter-bar" },
      fileIn,
      action("Upload file", "Uploading…", async () => {
        if (!fileIn.files || !fileIn.files.length) { toast("Choose a file first", true); return; }
        const fd = new FormData();
        fd.append("file", fileIn.files[0]);
        await apiForm("/api/grib/upload", fd);
        fileIn.value = "";
        toast("Forecast archived");
        loadAll();
      }, "btn-primary"),
      action("Fetch NOAA GFS now", "Fetching…", async () => {
        await post("/api/grib/fetch");
        toast("Regional GFS GRIB2 saved");
        loadAll();
      })),
    gr.error && h("p", { class: "form-error" }, "Last GFS pull: " + gr.error));

  const files = gr.files || [];
  const table = panel("Archived forecasts & GRIB files", null,
    files.length ? h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" },
      h("thead", null, h("tr", null, h("th", null, "File"), h("th", null, "Header summary"), h("th", null, "Source"), h("th", { class: "num" }, "Size"), h("th", null, "Saved"), h("th", null, ""))),
      h("tbody", null, files.map((f) => h("tr", null,
        h("td", { class: "call-cell" }, f.filename),
        h("td", null, f.meta ? f.meta.summary : "–"),
        h("td", { class: "muted small" }, f.source),
        h("td", { class: "num" }, fmtBytes(f.size_bytes)),
        h("td", { class: "time-cell" }, stamp(f.uploaded_at)),
        h("td", null, h("div", { class: "btn-row" },
          h("a", { class: "btn btn-small", href: "/api/grib/" + encodeURIComponent(f.id) + "/download" }, "Download"),
          S.authed && h("button", { type: "button", class: "btn btn-small btn-quiet", onclick: async () => { try { await api("/api/grib/" + encodeURIComponent(f.id), { method: "DELETE" }); loadAll(); } catch (e) { toast(e.message, true); } } }, "Delete"))))))))
      : empty("No GRIB or Winlink text files archived yet."));

  const pkt = panel("Passive 300-baud HF packet (Dire Wolf)", null,
    h("div", { class: "filter-bar" },
      h("label", { class: "inline" }, "Dial MHz ", pktFreq),
      pktOn ? action("Stop", "Stopping…", async () => { await post("/api/hfpacket/stop"); }, "btn-danger")
        : action("Listen 15 min", "Starting…", async () => { await post("/api/hfpacket/listen", { freq_mhz: +pktFreq.value, minutes: 15 }); toast("Listening for 300-baud HF packet"); }, "btn-primary")),
    h("p", { class: "muted small spacer-top" }, "Decoded AX.25 frames appear on the Live page under HF packet."));

  const gw = panel("HF Winlink / data gateway reference (offline)", null,
    h("div", { class: "table-wrap" }, h("table", { class: "data-table compact" },
      h("thead", null, h("tr", null, h("th", null, "Region"), h("th", null, "Modes"), h("th", null, "Dial MHz"), h("th", null, "Notes"))),
      h("tbody", null, (gr.gateways || []).map((g) => h("tr", null, h("td", { class: "call-cell" }, g.region), h("td", null, g.mode), h("td", null, g.dial_mhz), h("td", { class: "muted small" }, g.note)))))));

  return h("div", null, upload, table, pkt, gw);
}

function draw() {
  if (S.view !== "radiofax" || !bodyBox) return;
  if (tabRow && tabRow.redraw) tabRow.redraw();
  const node = tab === "charts" ? drawCharts() : tab === "bulletins" ? drawBulletins() : tab === "schedule" ? drawSchedule() : drawGrib();
  fill(bodyBox, node);
}

export const radiofax = {
  id: "radiofax", label: "Radiofax",
  build(root) {
    tabRow = chips(() => [["charts", "WEFAX Charts"], ["bulletins", "Bulletins (NAVTEX / RTTY / CW)"], ["schedule", "Schedule"], ["grib", "Winlink & GRIB"]], () => tab, (v) => { tab = v; draw(); }, "HF data sections");
    bodyBox = h("div", { class: "spacer-top" });
    add(root, [head("Radiofax & HF Data", "Marine weather facsimile charts, NAVTEX/RTTY/CW text bulletins, propagation-aware schedules, and GRIB/Winlink archive.", tabRow), bodyBox]);
  },
  show() { loadAll(); },
  tick(n) { if (n % 15 === 0) loadAll(); }
};
on("radiofax", (d) => {
  if (rfax && d) {
    if (d.progress) rfax.progress = d.progress;
    if (d.chart) {
      imgVer++;
      const i = rfax.charts.findIndex((x) => x.id === d.chart.id);
      if (i < 0) rfax.charts.unshift(d.chart); else rfax.charts[i] = d.chart;
    }
    if (d.deleted) rfax.charts = rfax.charts.filter((x) => x.id !== d.deleted);
  }
  if (S.view === "radiofax" && tab === "charts") draw();
});
on("bulletin", (d) => {
  if (bul && d) {
    if (d.partial) bul.partial = d.partial;
    if (d.bulletin) bul.bulletins.unshift(d.bulletin);
  }
  if (S.view === "radiofax" && tab === "bulletins") draw();
});
on("radio", () => { if (S.view === "radiofax" && tab === "grib") draw(); });
on("timemode", draw);
