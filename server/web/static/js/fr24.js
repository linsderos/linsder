// Official Flightradar24 (fr24feed) data sharing status, step-by-step setup, and LAN Beast TCP feed.
import { S, h, fill, on, emit, api, post, panel, action, tag, stamp, num, toast, ask, link, modeName } from "./core.js";

const FEED_STATS_URL = "https://www.flightradar24.com/account/feed-stats";
let state = null;
let pollTimer = null;
let wantScroll = false;

export function openFR24Settings() {
  wantScroll = true;
  if (S.view === "settings") scrollIfNeeded();
  else location.hash = "#settings";
}

function scrollIfNeeded() {
  if (!wantScroll) return;
  wantScroll = false;
  requestAnimationFrame(() => {
    const el = document.getElementById("fr24-section");
    if (el) el.scrollIntoView({ behavior: "smooth", block: "start" });
  });
}

function copyBtn(text, label) {
  return h("button", {
    type: "button", class: "btn btn-small",
    onclick: () => {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(() => toast((label || "Text") + " copied")).catch(() => toast(text));
      } else {
        toast(text);
      }
    }
  }, "Copy");
}

function codeLine(text, label) {
  return h("div", { class: "code-copy" }, h("code", null, text), copyBtn(text, label));
}

function codeBlock(text, label) {
  return h("div", { class: "code-block-wrap" }, h("pre", { class: "code-block" }, text), copyBtn(text, label));
}

function statusTag(s) {
  if (!s) return tag("none", "Checking…");
  if (s.installing) return tag("fair", "Installing…");
  if (s.connected) return tag("good", s.radar_code ? "Sharing (" + s.radar_code + ")" : "Connected");
  if (s.running) return tag("fair", s.feed_status === "connecting" ? "Connecting" : (s.feed_status || "Running"));
  if (s.enabled && s.error) return tag("bad", "Stopped");
  if (s.enabled) return tag("warn", "Waiting");
  if (s.beast_lan) return tag("fair", "LAN feed only");
  return tag("none", "Off");
}

async function fetchFR24() {
  try {
    state = await api("/api/fr24");
    emit("fr24-state", state);
    if (state.installing) {
      clearTimeout(pollTimer);
      pollTimer = setTimeout(fetchFR24, 1500);
    }
  } catch (_) { /* keep existing */ }
}

on("fr24", (d) => {
  state = d;
  emit("fr24-state", state);
  if (d && d.installing) {
    clearTimeout(pollTimer);
    pollTimer = setTimeout(fetchFR24, 1500);
  }
});

// Compact live summary card rendered on the Aircraft view.
export function createFR24Summary() {
  const box = h("div", { class: "fr24-summary" });
  const draw = () => {
    const s = state;
    if (!s) {
      fill(box, h("div", { class: "fr24-summary-row" }, tag("none", "Off by default"), h("span", { class: "muted" }, "Share your 1090 MHz ADS-B reception with Flightradar24 using the official fr24feed client."), h("button", { type: "button", class: "btn btn-small push", onclick: openFR24Settings }, "Set up steps")));
      return;
    }
    const detail = s.connected
      ? `${num(s.tracked_ac)} aircraft tracked${s.rx_connected ? "" : " · waiting for ADS-B receiver"}`
      : s.beast_lan && !s.enabled
        ? `Exposing Beast TCP on ${s.local_ip || "this host"}:${s.beast_port}`
        : s.enabled
          ? (s.error || "Waiting to connect to Flightradar24")
          : "Opt-in only. Nothing is sent until you install official fr24feed and add your sharing key.";
    const warn = (s.enabled || s.beast_lan) && !s.adsb_active;
    fill(box,
      h("div", { class: "fr24-summary-row" },
        statusTag(s),
        h("span", { class: "muted" }, detail),
        warn && tag("warn", "Receiver on " + modeName(s.radio_mode)),
        h("span", { class: "push btn-row" },
          link(s.share_url || "https://www.flightradar24.com/share-your-data", "FR24 Share Your Data"),
          h("button", { type: "button", class: "btn btn-small", onclick: openFR24Settings }, s.enabled || s.beast_lan ? "Manage" : "Set up steps"))));
  };
  on("fr24-state", draw);
  on("radio", () => { if (state) { state.radio_mode = S.status && S.status.radio ? S.status.radio.mode : state.radio_mode; state.adsb_active = state.radio_mode === "adsb"; draw(); } });
  draw();
  return panel("Flightradar24 data sharing", null, box);
}

export function refreshFR24() {
  return fetchFR24();
}

// Full step-by-step official Flightradar24 setup panel for Settings.
export function createFR24Settings() {
  const headStatus = h("span");
  const body = h("div");
  const root = h("section", { class: "panel", id: "fr24-section" },
    h("div", { class: "panel-head" }, h("h2", null, "Flightradar24 data sharing"), headStatus),
    body);

  // Persistent form controls kept across SSE telemetry updates so typing is never lost.
  const keyIn = h("input", { type: "password", autocomplete: "off", spellcheck: "false", placeholder: "16-character fr24key" });
  const enCb = h("input", { type: "checkbox" });
  const mlatCb = h("input", { type: "checkbox" });
  const webCb = h("input", { type: "checkbox" });
  const beastPortIn = h("input", { type: "number", min: 1024, max: 65535 });
  const lanCb = h("input", { type: "checkbox" });
  const avrPortIn = h("input", { type: "number", min: 1024, max: 65535 });
  const clearKeyCb = h("input", { type: "checkbox" });
  let dirty = false;
  [keyIn, enCb, mlatCb, webCb, beastPortIn, lanCb, avrPortIn, clearKeyCb].forEach((el) => {
    el.addEventListener("input", () => { dirty = true; });
    el.addEventListener("change", () => { dirty = true; });
  });

  function syncInputs(s) {
    if (dirty || !s) return;
    keyIn.placeholder = s.configured ? "Key saved (leave blank to keep it)" : "Paste your 16-character fr24key";
    enCb.checked = !!s.enabled;
    mlatCb.checked = !!s.mlat;
    webCb.checked = !!s.allow_web_ui;
    beastPortIn.value = String(s.beast_port || 30005);
    lanCb.checked = !!s.beast_lan;
    avrPortIn.value = String(s.avr_port || 30002);
    clearKeyCb.checked = false;
  }

  async function saveMain() {
    const patch = {
      enabled: enCb.checked,
      mlat: mlatCb.checked,
      allow_web_ui: webCb.checked,
      beast_port: Number(beastPortIn.value) || 30005
    };
    const kv = keyIn.value.trim();
    if (clearKeyCb.checked) patch.key = "";
    else if (kv) patch.key = kv;
    const cfg = await api("/api/config", { method: "PUT", body: { fr24: patch } });
    S.config = cfg;
    keyIn.value = "";
    clearKeyCb.checked = false;
    dirty = false;
    toast("Flightradar24 settings saved");
    await fetchFR24();
  }

  async function saveLAN() {
    const cfg = await api("/api/config", {
      method: "PUT",
      body: { fr24: { beast_lan: lanCb.checked, beast_port: Number(beastPortIn.value) || 30005, avr_port: Number(avrPortIn.value) || 30002 } }
    });
    S.config = cfg;
    dirty = false;
    toast("LAN Beast TCP feed updated");
    await fetchFR24();
  }

  const step = (n, title, badgeNode, ...kids) =>
    h("div", { class: "fr24-step" },
      h("div", { class: "fr24-step-head" },
        h("span", { class: "fr24-step-num" }, String(n)),
        h("strong", null, title),
        h("span", { class: "push" }, badgeNode)),
      h("div", { class: "fr24-step-body" }, kids));

  const draw = () => {
    const s = state;
    fill(headStatus, statusTag(s));
    if (!s) {
      fill(body, h("p", { class: "muted" }, "Loading Flightradar24 status…"));
      return;
    }
    syncInputs(s);

    const ip = s.local_ip || "linsder.local";
    const bp = s.beast_port || 30005;
    const ap = s.avr_port || 30002;
    const iniSnippet = `receiver="beast-tcp"\nfr24key="YOUR_SHARING_KEY"\nhost="${ip}:${bp}"\nbs="no"\nraw="no"\nmlat="${s.mlat ? "yes" : "no"}"\nmlat-without-gps="${s.mlat ? "yes" : "no"}"`;
    const composeSnippet = `services:\n  fr24feed:\n    image: ghcr.io/sdr-enthusiasts/docker-flightradar24:latest\n    container_name: fr24feed\n    restart: unless-stopped\n    environment:\n      - FR24KEY=YOUR_SHARING_KEY\n      - BEASTHOST=${ip}\n      - BEASTPORT=${bp}\n      - MLAT=${s.mlat ? "yes" : "no"}\n    ports:\n      - 8754:8754`;

    const notices = [];
    if (s.demo_mode) notices.push(h("p", { class: "notice-inline" }, tag("fair", "Demo"), " No binary is downloaded and no data leaves this station in demo mode."));
    if (!s.supported) notices.push(h("p", { class: "notice-inline" }, tag("warn", "External only"), " " + (s.unsupported_why || "Official fr24feed is unavailable on this CPU architecture. Use the LAN Beast TCP feed below.")));
    if (!s.data_persistent && s.installed) notices.push(h("p", { class: "notice-inline" }, tag("warn", "Temporary storage"), " This stick has no persistent data partition, so fr24feed and its key will be cleared after a reboot."));
    if ((s.enabled || s.beast_lan) && !s.adsb_active) {
      notices.push(h("div", { class: "fr24-alert" },
        tag("warn", "Receiver is on " + modeName(s.radio_mode)),
        h("span", null, " Linsder uses one RTL-SDR dongle. Flightradar24 only receives aircraft while ADS-B (1090 MHz) is running."),
        action("Switch to ADS-B only", "Switching…", async () => {
          S.status.radio = await post("/api/mode", { mode: "adsb" });
          emit("radio");
          toast("Pinned receiver to ADS-B (1090 MHz)");
          fetchFR24();
        }, "btn-primary btn-small")));
    }
    if (s.error) notices.push(h("p", { class: "form-error" }, s.error));
    if (s.install_error) notices.push(h("p", { class: "form-error" }, "Install error: " + s.install_error));

    const statsGrid = (s.running || s.connected) ? h("div", { class: "stats spacer-top" },
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "FR24 link"), h("div", { class: "stat-value" }, s.connected ? "Connected" : (s.feed_status || "Connecting")), s.radar_code && h("div", { class: "stat-note" }, "Radar " + s.radar_code)),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Receiver"), h("div", { class: "stat-value" }, s.rx_connected ? "Connected" : "Waiting"), s.rx_status && h("div", { class: "stat-note" }, s.rx_status)),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Tracked aircraft"), h("div", { class: "stat-value" }, num(s.tracked_ac)), h("div", { class: "stat-note" }, `${num(s.tracked_adsb)} ADS-B · ${num(s.tracked_other)} other`)),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "MLAT"), h("div", { class: "stat-value" }, !s.mlat ? "Off" : s.mlat_ok ? "OK" : "Pending"), s.mlat && h("div", { class: "stat-note" }, `${num(s.mlat_seen)} seen${s.mlat_mode ? " (" + s.mlat_mode + ")" : ""}`)),
      h("div", { class: "stat" }, h("div", { class: "stat-label" }, "Timing"), h("div", { class: "stat-value" }, s.timing_source || "–"), s.last_update && h("div", { class: "stat-note" }, "Updated " + stamp(s.last_update)))) : null;

    fill(body,
      h("p", { class: "muted small" },
        "Share your ADS-B reception with Flightradar24 from Linsder's existing ", h("code", null, "readsb"), " receiver. ",
        "Off by default — nothing is sent anywhere until you install the official unmodified ", h("code", null, "fr24feed"),
        " binary (downloaded on demand from ", h("code", null, "repo-feed.flightradar24.com"), " under Flightradar24's binary licence, never bundled inside Linsder images), add your key, and enable sharing."),
      notices,
      h("div", { class: "fr24-steps" },
        step(1, "Get a Flightradar24 account & sharing key",
          s.configured ? tag("good", "Key saved") : tag("none", "Needed"),
          h("p", null, "Create or sign in to your Flightradar24 account on the official ", link(s.share_url, "Share your ADS-B data"), " page. Already have a key? Find it there or use ", link(s.forgot_key_url, "forgotten key recovery"), "."),
          h("p", { class: "muted small" }, "Need a brand-new sharing key generated directly? SSH into this station and run the official interactive signup wizard (it installs fr24feed if needed, runs ", h("code", null, "fr24feed --signup"), ", and imports the key into Linsder automatically):"),
          codeLine("linsder-cli fr24 signup", "Signup command")),

        step(2, "Install official fr24feed on this station",
          s.installing ? tag("fair", "Downloading…") : s.installed ? tag("good", s.version || "Installed") : tag("none", "Not installed"),
          h("p", { class: "muted small" }, `Target architecture: ${s.arch}. Verified via SHA-256 against Flightradar24's official APT repository index and stored in /data/fr24/bin/fr24feed.`),
          h("div", { class: "btn-row" },
            s.supported && h("button", {
              type: "button", class: "btn btn-small" + (s.installed ? "" : " btn-primary"), disabled: s.installing,
              onclick: async () => {
                try {
                  state = await post("/api/fr24/install");
                  emit("fr24-state", state);
                  clearTimeout(pollTimer);
                  pollTimer = setTimeout(fetchFR24, 1500);
                  toast("Downloading official fr24feed…");
                } catch (e) { toast(e.message, true); }
              }
            }, s.installing ? "Installing…" : s.installed ? "Reinstall / update" : "Install official fr24feed"),
            s.installed && h("button", {
              type: "button", class: "btn btn-small btn-danger",
              onclick: () => ask("Remove official fr24feed?", "This stops sharing and deletes the downloaded fr24feed binary and config from /data/fr24.", "Uninstall", async () => {
                try {
                  state = await post("/api/fr24/uninstall");
                  dirty = false;
                  emit("fr24-state", state);
                  toast("Official fr24feed removed");
                } catch (e) { toast(e.message, true); }
              })
            }, "Uninstall"))),

        step(3, "Configure your key & enable sharing",
          s.enabled && s.configured ? tag("good", "Enabled") : s.configured ? tag("fair", "Ready") : tag("none", "Off"),
          h("div", { class: "form-grid" },
            h("label", { class: "field wide" }, h("span", null, "Flightradar24 sharing key (fr24key)"), keyIn,
              h("small", { class: "muted" }, "Stored privately in /data/fr24/fr24feed.ini (mode 0600) and hidden from visitors.")),
            h("label", { class: "field" }, h("span", null, "Local Beast TCP port"), beastPortIn, h("small", { class: "muted" }, "Default 30005")),
            h("label", { class: "check-item full" }, enCb, h("span", null, "Enable official Flightradar24 sharing (runs fr24feed alongside readsb)")),
            h("label", { class: "check-item full" }, mlatCb, h("span", null, "Participate in MLAT (turn off if you already feed MLAT to another client)")),
            h("label", { class: "check-item full" }, webCb, h("span", null, "Expose fr24feed's own web status page on LAN port 8754 (off = localhost only, safer)")),
            s.configured && h("label", { class: "check-item full" }, clearKeyCb, h("span", null, "Clear saved sharing key"))),
          h("div", { class: "btn-row spacer-top" },
            action("Save & apply", "Saving…", saveMain, "btn-primary"),
            s.enabled && action("Restart feeder", "Restarting…", async () => { state = await post("/api/fr24/restart"); emit("fr24-state", state); toast("Restarting fr24feed"); }),
            s.web_ui_url && link(s.web_ui_url, "Open fr24feed :8754"))),

        step(4, "Pin receiver to ADS-B (1090 MHz) for 24/7 feeding",
          s.adsb_active ? tag("good", "ADS-B active") : tag("warn", modeName(s.radio_mode)),
          h("p", { class: "muted small" }, "With one RTL-SDR dongle, Auto patrol visits ADS-B only briefly per cycle. For continuous Flightradar24 uptime and MLAT eligibility, pin the receiver to ADS-B (1090 MHz)."),
          h("div", { class: "btn-row" },
            action(s.adsb_active ? "Return to Auto patrol" : "Switch to ADS-B only", "Switching…", async () => {
              const target = s.adsb_active ? "auto" : "adsb";
              S.status.radio = await post("/api/mode", { mode: target });
              emit("radio");
              toast("Switched to " + modeName(target));
              fetchFR24();
            }, s.adsb_active ? "btn-small" : "btn-primary btn-small"))),

        step(5, "Verify live data sharing",
          s.connected ? tag("good", "Live") : tag("none", "Waiting"),
          statsGrid || h("p", { class: "muted small" }, "Once enabled and running in ADS-B mode, connection state, radar code (T-…), tracked aircraft, and MLAT health appear here automatically."),
          h("p", { class: "muted small spacer-top" }, "Confirm your feeder in your Flightradar24 account at ", link(FEED_STATS_URL, "Feed stats"), "."))),

      h("details", { class: "fr24-lan spacer-top", open: !!s.beast_lan },
        h("summary", null, "Alternative: feed an external fr24feed on your LAN (Raspberry Pi / Docker)"),
        h("p", { class: "muted small" }, "Prefer running fr24feed on another computer? Enable LAN output below so Linsder's readsb streams Beast TCP and AVR raw packets on your local network — no extra software is installed on this station."),
        h("div", { class: "form-grid" },
          h("label", { class: "check-item full" }, lanCb, h("span", null, "Expose readsb Beast TCP and AVR TCP on LAN")),
          h("label", { class: "field" }, h("span", null, "Beast TCP port"), h("span", { class: "muted" }, String(bp) + " (set in Step 3)")),
          h("label", { class: "field" }, h("span", null, "AVR raw TCP port"), avrPortIn, h("small", { class: "muted" }, "Default 30002"))),
        h("div", { class: "btn-row spacer-top" }, action("Save LAN feed", "Saving…", saveLAN)),
        h("p", { class: "muted small spacer-top" }, "Copy into ", h("code", null, "/etc/fr24feed.ini"), " on your external feeder:"),
        codeBlock(iniSnippet, "fr24feed.ini"),
        h("p", { class: "muted small spacer-top" }, "Or run with Docker Compose:"),
        codeBlock(composeSnippet, "docker-compose.yml")));

    scrollIfNeeded();
  };

  on("fr24-state", draw);
  on("radio", () => {
    if (state && S.status && S.status.radio) {
      state.radio_mode = S.status.radio.mode;
      state.adsb_active = state.radio_mode === "adsb";
      draw();
    }
  });
  draw();
  return root;
}
