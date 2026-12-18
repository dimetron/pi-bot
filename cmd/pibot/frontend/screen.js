// The agent computer's screen as a split pane in the chat window (spec 103).
// Go fetches a single-use ticket with the saved token (AgentComputerTicket);
// this module opens desktop-gw's /ws/screen with it, draws the JPEG frames on
// a canvas and, only after "Take control", sends input. The wire protocol is
// desktop-gw's own viewer's (desktop-gw/html-client.html, input.go): a JSON
// hello {w, h, control}, then binary JPEG frames; input is JSON
// {t: move|button|wheel|key, x, y, b, down, dy, keysym}.
// The pane also has a Terminal view (spec 118, terminal.js): a shell on the
// same computer. While it shows, the screen stream is paused.

import { createTerminal } from "/terminal.js";

const MIN_PANE = 320; // px, for both the screen and the conversation
const MAX_SCALE = 2;

export function createScreen({ api, toast, load, save, Events, beforeOpen, afterClose }) {
  const $ = (id) => document.getElementById(id);
  const layout = $("chat-layout"), pane = $("screen-pane"), stage = $("screen-stage"), canvas = $("screen-canvas");
  const status = $("screen-status"), ctl = $("screen-control"), msg = $("screen-msg");
  const ctx2d = canvas.getContext("2d");
  const s = { mode: "screen", open: false, gen: 0, ws: null, w: 0, h: 0, allowed: false, control: false, frames: 0, retry: 0, tries: 0, everLive: false, paused: false };

  const term = createTerminal({
    api,
    host: $("terminal-host"),
    setStatus: (text, live) => {
      if (s.mode !== "terminal") return;
      status.textContent = text;
      status.classList.toggle("live", live);
    },
  });

  // ---- Open / close ----------------------------------------------------------
  // open shows the pane in a view: "screen" (the default) or "terminal".
  function open(mode) {
    mode = mode === "terminal" ? "terminal" : "screen";
    if (s.open) {
      setMode(mode);
      if (mode === "screen") canvas.focus();
      return;
    }
    beforeOpen();
    s.open = true;
    pane.hidden = false;
    layout.classList.add("screen-open");
    setWidth(Number(load("pibot.screenWidth")) || 0);
    s.tries = 0;
    setMode(mode);
  }

  // setMode switches the stage between the screen stream and the terminal.
  function setMode(mode) {
    s.mode = mode;
    pane.classList.toggle("terminal", mode === "terminal");
    for (const b of $("screen-mode").querySelectorAll("button")) b.setAttribute("aria-pressed", String(b.dataset.mode === mode));
    $("terminal-host").hidden = mode !== "terminal";
    canvas.style.display = mode === "terminal" ? "none" : ""; // the stylesheet's display beats [hidden]
    if (mode === "terminal") {
      pauseStream();
      showMessage("");
      term.show();
    } else {
      term.hide();
      if (s.open && !s.ws && !document.hidden) {
        s.tries = 0;
        connect();
      }
    }
  }
  $("screen-mode").addEventListener("click", (e) => {
    const b = e.target.closest("button[data-mode]");
    if (b && s.open) setMode(b.dataset.mode);
  });

  // pauseStream drops the screen stream (Terminal view, hidden window, close).
  function pauseStream() {
    s.gen++;
    clearTimeout(s.retry);
    setControl(false);
    if (s.ws) { const ws = s.ws; s.ws = null; ws.close(); }
  }

  function close() {
    if (!s.open) return;
    s.open = false;
    s.paused = false;
    pauseStream();
    term.close(); // hangs up the shell
    s.mode = "screen";
    pane.classList.remove("terminal");
    setFill(false);
    pane.hidden = true;
    layout.classList.remove("screen-open");
    afterClose();
  }

  // ---- Stream ----------------------------------------------------------------
  async function connect() {
    if (s.mode !== "screen") return;
    const gen = ++s.gen;
    clearTimeout(s.retry);
    showMessage("");
    setStatus(s.everLive ? "Reconnecting…" : "Connecting…");
    // A ticket request wakes a sleeping computer, which takes a few seconds.
    const slow = setTimeout(() => gen === s.gen && setStatus("Waking the computer…"), 1500);
    let t;
    try {
      t = await api("AgentComputerTicket");
    } catch (err) {
      clearTimeout(slow);
      if (gen === s.gen && s.open) fail(String(err?.message || err));
      return;
    }
    clearTimeout(slow);
    if (gen !== s.gen || !s.open) return;
    if (s.ws) { const old = s.ws; s.ws = null; old.close(); } // Retry while connected
    const ws = new WebSocket(t.wsUrl + "?ticket=" + encodeURIComponent(t.ticket));
    ws.binaryType = "blob";
    s.ws = ws;
    let drawing = false, pending = null;
    ws.onmessage = async (ev) => {
      if (s.ws !== ws) return;
      if (typeof ev.data === "string") {
        const hello = JSON.parse(ev.data);
        s.w = canvas.width = hello.w;
        s.h = canvas.height = hello.h;
        s.allowed = !!hello.control && !!t.control;
        s.everLive = true;
        s.tries = 0;
        ctl.disabled = !s.allowed;
        ctl.title = s.allowed ? "Send your mouse and keyboard to the computer" : "The computer is view-only";
        setStatus("Live");
        fit();
        return;
      }
      s.frames++;
      pending = ev.data; // newest frame wins
      if (drawing) return;
      drawing = true;
      while (pending) {
        const blob = pending;
        pending = null;
        try {
          const bmp = await createImageBitmap(blob);
          ctx2d.drawImage(bmp, 0, 0);
          bmp.close();
        } catch (_) { /* a bad frame is skipped */ }
      }
      drawing = false;
    };
    ws.onclose = (ev) => {
      if (s.ws !== ws) return;
      s.ws = null;
      setControl(false);
      if (!s.open) return;
      setStatus("Reconnecting…" + (ev.reason ? ` (${ev.reason})` : ""));
      retryLater(2000, ev.reason || "The connection closed.");
    };
  }

  // A hidden window (closed to the tray, minimised, another Space) drops the
  // stream: nobody is watching, and an open stream keeps the computer from
  // its idle sleep (spec 101). Showing the window again reconnects.
  // The Terminal view keeps its shell while hidden: closing it would lose the work.
  document.addEventListener("visibilitychange", () => {
    if (!s.open || s.mode !== "screen") return;
    if (document.hidden && !s.paused) {
      s.paused = true;
      pauseStream();
      showMessage("");
      setStatus("Paused while hidden");
    } else if (!document.hidden && s.paused) {
      s.paused = false;
      s.tries = 0;
      connect();
    }
  });

  function fail(text) {
    if (text.includes("no agent computer token")) {
      close();
      toast(text);
      Events.Emit("open-settings"); // Settings has the token field
      return;
    }
    setStatus("Not connected");
    showMessage(text);
    retryLater(5000, text);
  }

  // Every ticket wakes the computer, so stop after a few failed tries rather
  // than keep waking one that was put to sleep; Retry starts over.
  function retryLater(ms, why) {
    if (++s.tries > 5) {
      setStatus("Not connected");
      showMessage(why);
      return;
    }
    s.retry = setTimeout(() => s.open && connect(), ms);
  }

  function setStatus(text) {
    if (s.mode !== "screen") return;
    status.textContent = text;
    status.classList.toggle("live", text === "Live");
  }
  setInterval(() => {
    if (s.open && s.ws && s.mode === "screen" && status.classList.contains("live")) status.textContent = `Live · ${s.frames} fps`;
    s.frames = 0;
  }, 1000);

  function showMessage(text) {
    msg.hidden = !text;
    msg.querySelector("span").textContent = text;
  }
  msg.querySelector("button").addEventListener("click", () => {
    s.tries = 0;
    connect();
  });

  // ---- Layout: divider, fit, fill ---------------------------------------------
  // The space the conversation and the screen share (the chats list excluded).
  function shared() {
    const chats = layout.classList.contains("chats-hidden") ? 0 : $("chats").getBoundingClientRect().width;
    return layout.clientWidth - chats;
  }
  function setWidth(px) {
    const w = Math.round(Math.min(Math.max(px || shared() / 2, MIN_PANE), Math.max(MIN_PANE, shared() - MIN_PANE)));
    layout.style.setProperty("--screen-w", w + "px");
    return w;
  }
  const divider = $("screen-divider");
  divider.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    divider.setPointerCapture(e.pointerId);
    layout.classList.add("resizing");
    const move = (ev) => setWidth(layout.getBoundingClientRect().right - ev.clientX);
    const up = () => {
      divider.removeEventListener("pointermove", move);
      layout.classList.remove("resizing");
      save("pibot.screenWidth", String(parseInt(getComputedStyle(layout).getPropertyValue("--screen-w"), 10)));
    };
    divider.addEventListener("pointermove", move);
    divider.addEventListener("lostpointercapture", up, { once: true }); // after pointerup and pointercancel
  });
  divider.addEventListener("dblclick", () => save("pibot.screenWidth", String(setWidth(0))));
  divider.addEventListener("keydown", (e) => {
    const cur = parseInt(getComputedStyle(layout).getPropertyValue("--screen-w"), 10);
    const step = { ArrowLeft: 24, ArrowRight: -24 }[e.key];
    if (step) {
      e.preventDefault();
      save("pibot.screenWidth", String(setWidth(cur + step)));
    }
  });
  addEventListener("resize", () => s.open && setWidth(parseInt(getComputedStyle(layout).getPropertyValue("--screen-w"), 10)));

  // Scale the desktop to the stage, keeping its aspect ratio.
  function fit() {
    if (!s.w || !s.h) return;
    const r = stage.getBoundingClientRect();
    const scale = Math.min(r.width / s.w, r.height / s.h, MAX_SCALE);
    canvas.style.width = Math.floor(s.w * scale) + "px";
    canvas.style.height = Math.floor(s.h * scale) + "px";
  }
  new ResizeObserver(fit).observe(stage);

  const fillBtn = $("screen-fill");
  function setFill(on) {
    document.body.classList.toggle("screen-fill", on);
    fillBtn.textContent = on ? "⤡" : "⤢";
    fillBtn.title = on ? "Back to the split view (Esc)" : "Fill the window";
    fillBtn.setAttribute("aria-pressed", String(on));
  }
  fillBtn.addEventListener("click", () => setFill(!document.body.classList.contains("screen-fill")));
  document.addEventListener("keydown", (e) => {
    // In the terminal, Esc belongs to the shell.
    if (e.key === "Escape" && !s.control && s.mode === "screen" && document.body.classList.contains("screen-fill")) setFill(false);
  });

  // ---- Toolbar ---------------------------------------------------------------
  $("screen-close").addEventListener("click", close);
  $("screen-popout").addEventListener("click", () => {
    close(); // one stream at a time
    Events.Emit("popout-agent-computer");
  });
  $("screen-browser").addEventListener("click", () => {
    Events.Emit("browser-agent-computer"); // Go opens it, so the token stays in Go
  });
  ctl.addEventListener("click", () => setControl(!s.control && s.allowed));

  // ---- Input (only while in control) -------------------------------------------
  function setControl(on) {
    if (!on && s.control) releaseKeys(); // send() needs control, so release first
    s.control = on;
    ctl.setAttribute("aria-pressed", String(on));
    ctl.textContent = on ? "Release (⌘⎋)" : "Take control";
    canvas.classList.toggle("control", on);
    if (on) canvas.focus();
  }
  function send(ev) {
    if (s.control && s.ws && s.ws.readyState === 1) s.ws.send(JSON.stringify(ev));
  }
  const clamp = (v, max) => Math.min(Math.max(v, 0), Math.max(max - 1, 0));
  function pos(e) {
    const r = canvas.getBoundingClientRect();
    return (last = { x: clamp(Math.round(((e.clientX - r.left) * s.w) / r.width), s.w), y: clamp(Math.round(((e.clientY - r.top) * s.h) / r.height), s.h) });
  }
  let last = { x: 0, y: 0 }; // the pointer's last remote position
  const held = new Set(); // mouse buttons pressed on the remote screen
  let moveQueued = null;
  canvas.addEventListener("mousemove", (e) => {
    if (!s.control) return;
    const first = !moveQueued;
    moveQueued = pos(e);
    if (first) requestAnimationFrame(() => { send({ t: "move", ...moveQueued }); moveQueued = null; });
  });
  const BUTTON = { 0: 1, 1: 2, 2: 3 };
  canvas.addEventListener("mousedown", (e) => {
    if (!s.control || !BUTTON[e.button]) return;
    e.preventDefault();
    canvas.focus();
    held.add(BUTTON[e.button]);
    send({ t: "button", b: BUTTON[e.button], down: true, ...pos(e) });
  });
  // On window, so a drag that ends outside the canvas still lets go.
  addEventListener("mouseup", (e) => {
    const b = BUTTON[e.button];
    if (!b || !held.delete(b)) return;
    if (e.target === canvas) e.preventDefault();
    send({ t: "button", b, down: false, ...pos(e) });
  });
  canvas.addEventListener("contextmenu", (e) => s.control && e.preventDefault());
  canvas.addEventListener("wheel", (e) => {
    if (!s.control) return;
    e.preventDefault();
    send({ t: "wheel", dy: Math.sign(e.deltaY) });
  }, { passive: false });

  // X11 keysyms: named keys, Latin-1 by code point, other Unicode as 0x01000000|cp.
  const NAMED = { Enter: 0xff0d, Backspace: 0xff08, Tab: 0xff09, Escape: 0xff1b, Delete: 0xffff, Insert: 0xff63,
    Home: 0xff50, ArrowLeft: 0xff51, ArrowUp: 0xff52, ArrowRight: 0xff53, ArrowDown: 0xff54, PageUp: 0xff55,
    PageDown: 0xff56, End: 0xff57, Shift: 0xffe1, Control: 0xffe3, Alt: 0xffe9, CapsLock: 0xffe5 };
  function keysym(key) {
    if (NAMED[key]) return NAMED[key];
    const f = /^F([1-9]|1[0-2])$/.exec(key);
    if (f) return 0xffbd + Number(f[1]);
    const chars = [...key];
    if (chars.length !== 1) return 0;
    const cp = chars[0].codePointAt(0);
    return cp < 0x100 ? cp : 0x01000000 | cp;
  }
  const down = new Map(); // KeyboardEvent.code -> keysym pressed, so release matches press
  function releaseKeys() {
    for (const k of down.values()) send({ t: "key", keysym: k, down: false });
    down.clear();
    for (const b of held) send({ t: "button", b, down: false, ...last });
    held.clear();
  }
  canvas.addEventListener("keydown", (e) => {
    if (!s.control) return;
    // ⌘ stays with PiBot; ⌘⎋ hands control back.
    if (e.metaKey || e.key === "Meta") {
      if (e.key === "Escape") { e.preventDefault(); setControl(false); }
      return;
    }
    const k = keysym(e.key);
    if (!k) return;
    e.preventDefault();
    down.set(e.code, k);
    send({ t: "key", keysym: k, down: true });
  });
  canvas.addEventListener("keyup", (e) => {
    if (!s.control || e.key === "Meta") return;
    const k = down.get(e.code);
    if (!k) return;
    e.preventDefault();
    down.delete(e.code);
    send({ t: "key", keysym: k, down: false });
  });
  canvas.addEventListener("blur", releaseKeys);

  return { open, close, isOpen: () => s.open };
}
