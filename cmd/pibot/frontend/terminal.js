// A shell in the agent computer, shown in the screen pane's Terminal view
// (spec 118). Go fetches a single-use shell ticket with the saved token
// (AgentComputerShellTicket); this module opens desktop-gw's /ws/shell with it
// and renders the terminal with ghostty-web (vendor/README.md), loaded on
// first use. Wire protocol (desktop-gw/shell.go): binary messages are
// terminal bytes both ways; text messages are JSON, {t: "resize", cols, rows}
// from here, {t: "hello"} first and {t: "exit", code} last from the gateway.

const RESIZE_DEBOUNCE = 100; // ms; each resize reflows the buffer once

let lib = null; // the ghostty-web module, after init()
async function ghostty() {
  if (!lib) {
    const m = await import("/vendor/ghostty-web.js");
    await m.init(); // the wasm must load before any Terminal exists
    lib = m;
  }
  return lib;
}

export function createTerminal({ api, host, setStatus }) {
  // started: a shell was opened since the pane opened (an ended one waits for New shell).
  const s = { term: null, fit: null, ws: null, gen: 0, live: false, started: false, shown: false, sent: "", timer: 0 };
  const enc = new TextEncoder();

  const view = document.createElement("div");
  view.className = "terminal-view";
  const note = document.createElement("div");
  note.className = "terminal-note";
  note.hidden = true;
  const noteText = document.createElement("span");
  const again = document.createElement("button");
  again.className = "small";
  again.type = "button";
  again.textContent = "New shell";
  again.addEventListener("click", () => start());
  note.append(noteText, " ", again);
  host.append(view, note);

  async function setup() {
    if (s.term) return s.term;
    const { Terminal, FitAddon } = await ghostty();
    const term = new Terminal({
      cursorBlink: true,
      fontSize: 13,
      lineHeight: 1.2,
      fontFamily: 'ui-monospace, "SF Mono", Menlo, "DejaVu Sans Mono", monospace',
      scrollback: 5000,
      macOptionIsMeta: true,
      theme: { background: "#16171a", foreground: "#d6d6d8", cursor: "#d6d6d8", selection: "rgba(255, 255, 255, 0.3)" },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(view);
    // ghostty-web consumes a key when this returns true. ⌘C and ⌘V are left to
    // the page (copy, paste); ⌘K clears; other ⌘ keys stay with PiBot.
    term.attachCustomKeyEventHandler((e) => {
      if (!e.metaKey || e.type !== "keydown") return false;
      if (e.code === "KeyC") {
        if (term.hasSelection()) navigator.clipboard?.writeText(term.getSelection()).catch(() => {});
        return true;
      }
      if (e.code === "KeyV") return false;
      if (e.code === "KeyK") term.clear();
      return true;
    });
    term.onData((d) => send(enc.encode(d)));
    term.onResize(() => sendSize());
    new ResizeObserver(() => scheduleFit()).observe(view);
    s.term = term;
    s.fit = fit;
    return term;
  }

  function send(data) {
    if (s.live && s.ws?.readyState === WebSocket.OPEN) s.ws.send(data);
  }
  // Report only the size the terminal applied, so the shell is never wider
  // than what is drawn.
  function sendSize() {
    const size = `${s.term.cols}x${s.term.rows}`;
    if (!s.live || size === s.sent) return;
    s.sent = size;
    s.ws.send(JSON.stringify({ t: "resize", cols: s.term.cols, rows: s.term.rows }));
    if (s.shown) setStatus(`Live · ${size}`, true);
  }
  function fitNow() {
    // A hidden pane measures 0×0; fitting then collapses the terminal.
    if (!s.term || !s.shown || view.clientWidth === 0 || view.clientHeight === 0) return;
    try { s.fit.fit(); } catch (_) { /* measured mid-layout; the next resize fits */ }
  }
  function scheduleFit() {
    clearTimeout(s.timer);
    s.timer = setTimeout(() => { fitNow(); sendSize(); }, RESIZE_DEBOUNCE);
  }

  // showNote shows text and New shell below the terminal; null hides it.
  function showNote(text) {
    note.hidden = text === null;
    noteText.textContent = text || "";
  }

  function end(line, status) {
    s.live = false;
    s.term?.write(`\r\n\x1b[2m${line}\x1b[0m\r\n`);
    if (s.shown) setStatus(status, false);
    showNote("");
  }

  // start opens a new shell; the old one, if any, is hung up.
  async function start() {
    const gen = ++s.gen;
    if (s.ws) { const old = s.ws; s.ws = null; old.close(); }
    s.live = false;
    s.started = true;
    s.sent = "";
    showNote(null);
    if (s.shown) setStatus("Connecting…", false);
    let term;
    try {
      term = await setup();
    } catch (err) {
      if (gen !== s.gen) return;
      setStatus("Not connected", false);
      showNote("The terminal didn't load: " + String(err?.message || err));
      return;
    }
    term.reset();
    fitNow();
    const slow = setTimeout(() => gen === s.gen && s.shown && setStatus("Waking the computer…", false), 1500);
    let t;
    try {
      t = await api("AgentComputerShellTicket");
    } catch (err) {
      clearTimeout(slow);
      if (gen !== s.gen) return;
      setStatus("Not connected", false);
      showNote(String(err?.message || err));
      return;
    }
    clearTimeout(slow);
    if (gen !== s.gen) return;
    const q = `?ticket=${encodeURIComponent(t.ticket)}&cols=${term.cols}&rows=${term.rows}`;
    const ws = new WebSocket(t.wsUrl + q);
    ws.binaryType = "arraybuffer";
    s.ws = ws;
    let exited = null;
    ws.onmessage = (ev) => {
      if (s.ws !== ws) return;
      if (typeof ev.data !== "string") return term.write(new Uint8Array(ev.data));
      let m;
      try { m = JSON.parse(ev.data); } catch (_) { return; }
      if (m.t === "hello") {
        s.live = true;
        s.sent = `${m.cols}x${m.rows}`;
        if (s.shown) setStatus(`Live · ${s.sent}`, true);
        sendSize(); // the pane may have changed while connecting
        if (s.shown) term.focus();
      } else if (m.t === "exit") {
        exited = m.code;
      }
    };
    ws.onclose = () => {
      if (s.ws !== ws) return;
      s.ws = null;
      if (exited !== null) return end(`[exited ${exited}]`, `Exited (${exited})`);
      if (!s.live) {
        setStatus("Not connected", false);
        showNote("The shell didn't start: the computer may be asleep or busy (at most 4 shells), or the connection dropped.");
        return;
      }
      end("[disconnected]", "Disconnected");
    };
  }

  return {
    // show displays the terminal and starts a shell the first time after the
    // pane opened. An ended shell waits for New shell.
    async show() {
      s.shown = true;
      if (!s.started) return start();
      if (s.live) setStatus(`Live · ${s.sent}`, true);
      else if (s.ws) setStatus("Connecting…", false);
      else setStatus(note.hidden ? "Not connected" : "Ended", false);
      scheduleFit();
      s.term?.focus();
    },
    hide() { s.shown = false; },
    // close hangs up the shell (desktop-gw sends SIGHUP when the socket closes).
    close() {
      s.gen++;
      s.shown = false;
      s.live = false;
      s.started = false;
      if (s.ws) { const ws = s.ws; s.ws = null; ws.close(); }
      s.term?.reset(); // the terminal and ghostty-web are kept for the next open
      showNote(null);
    },
  };
}
