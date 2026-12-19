// pi-bot UI. Plain ES module, no build step: every call goes to the Go
// desktop.Service through the Wails runtime, and replies stream in as
// "chat" events. Agent HTML is rendered in Go (goldmark, raw HTML omitted).
import { Browser, Call, Events } from "/wails/runtime.js";
import { mascotSVG } from "/mascot.js";
import { createScreen } from "/screen.js";
import { createDashboards } from "/dashboards.js";
import { isDark } from "/theme.js";

const SVC = "github.com/dimetron/pi-bot/internal/desktop.Service.";
const api = (method, ...args) => Call.ByName(SVC + method, ...args);
const $ = (id) => document.getElementById(id);
const logUI = (msg) => api("Log", String(msg)).catch(() => {});
window.addEventListener("error", (e) => logUI(`error: ${e.message} at ${e.filename}:${e.lineno}`));
window.addEventListener("unhandledrejection", (e) => logUI(`rejection: ${e.reason?.message || e.reason}`));

// Only macOS has the hidden-inset title bar (window controls drawn over the
// page) and a translucent window backdrop; elsewhere the page is opaque.
if (!navigator.userAgent.includes("Mac OS X")) document.documentElement.classList.add("non-mac");

const state = {
  agents: [],
  agent: null,          // selected agent
  sessions: [],
  sessionId: "",
  turns: new Map(),     // replies in progress by session id, "" for a chat not created yet (spec 115)
  queues: new Map(),    // messages typed during a reply, by session id (spec 110, 115)
  unread: new Set(),    // chats whose reply ended while another chat was open
  pause: null,          // a .pause-msg waiting for an answer (spec 109)
  group: load("pibot.group") || "", // sidebar group filter; "" shows all
  alerts: [],           // finished scheduled runs (internal/watch), newest first
};

// state.turn is the open chat's reply and state.queue its queued messages;
// other chats keep theirs in the maps above while they run in the background.
Object.defineProperties(state, {
  turn: { get: () => state.turns.get(state.sessionId) || null },
  queue: {
    get: () => {
      if (!state.queues.has(state.sessionId)) state.queues.set(state.sessionId, []);
      return state.queues.get(state.sessionId);
    },
    set: (v) => state.queues.set(state.sessionId, v),
  },
});

// ---------- helpers ----------

// Browser storage is a per-viewer convenience only; it may be unavailable.
function load(key) {
  try { return localStorage.getItem(key); } catch { return null; }
}
function save(key, value) {
  try { localStorage.setItem(key, value); } catch {}
}

function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") node.className = v;
    else if (k === "html") node.innerHTML = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else if (v !== undefined && v !== null && v !== false) node.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c !== null && c !== undefined) node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

function hue(name) {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.codePointAt(0)) >>> 0;
  return h % 360;
}

// Harness marks (icons/harness, see its README). Single-colour marks are
// black files that CSS inverts in dark mode; the others keep their colours.
const HARNESS_ICONS = { adk: "Google ADK", "claude-code": "Claude Code", codex: "Codex", cursor: "Cursor", opencode: "OpenCode", hermes: "Hermes Agent", openclaw: "OpenClaw", pi: "Pi" };
const COLOUR_ICONS = new Set(["adk", "claude-code", "openclaw"]);

// avatar is the agent's mascot on the managed ADK runtime (spec 102), the
// harness mark when the agent runs on another known product (Claude Code,
// Codex, Pi, ...), otherwise a coloured letter tile.
function avatar(name, ready, icon, mascot) {
  const a = mascot
    ? el("span", { class: "avatar mascot", title: name }, mascotSVG(mascot))
    : HARNESS_ICONS[icon]
    ? el("span", { class: "avatar harness" + (COLOUR_ICONS.has(icon) ? "" : " mono"), title: `Runs on ${HARNESS_ICONS[icon]}` },
      el("img", { src: `/icons/harness/${icon}.svg`, alt: HARNESS_ICONS[icon], draggable: "false" }))
    : el("span", { class: "avatar", style: `background:hsl(${hue(name)} 55% 52%)` }, (name.trim()[0] || "?").toUpperCase());
  if (ready !== undefined) a.append(el("span", { class: "dot" + (ready ? " ready" : ""), title: ready ? "Ready" : "Not ready" }));
  return a;
}

function when(iso) {
  if (!iso || iso.startsWith("0001")) return "";
  const d = new Date(iso);
  const today = new Date().toDateString() === d.toDateString();
  return today ? d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : d.toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
}

let toastTimer;
// toast shows a short message; errors by default, kind "info" for news
// such as a reply that finished in the background, which onclick can open.
function toast(message, kind = "", onclick) {
  document.querySelector(".toast")?.remove();
  const t = el("div", { class: "toast" + (kind ? " " + kind : ""), onclick: onclick && (() => { t.remove(); onclick(); }) }, message);
  document.querySelector("main").append(t);
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.remove(), 6000);
}

async function guard(fn) {
  try {
    return await fn();
  } catch (err) {
    toast(String(err?.message || err));
    throw err;
  }
}

// External links open in the browser, never inside the app webview.
document.addEventListener("click", (e) => {
  const a = e.target.closest("a[href]");
  if (!a) return;
  e.preventDefault();
  const href = a.getAttribute("href");
  if (/^https?:\/\//i.test(href)) Browser.OpenURL(href);
});

// ---------- views ----------

function showView(name) {
  document.querySelectorAll(".tabs button").forEach((b) => b.classList.toggle("active", b.dataset.view === name));
  document.querySelectorAll(".view").forEach((v) => v.classList.toggle("active", v.id === "view-" + name));
  // The agent list stays in the sidebar for both views (spec 112).
  dashboards.visible(name === "dashboards");
}
document.querySelectorAll(".tabs button").forEach((b) => b.addEventListener("click", () => showView(b.dataset.view)));

// Dashboards tab (spec 112). A chat opens through revealAgent, as from alerts.
const dashboards = createDashboards({
  api, el, morph, load, save, avatar,
  openChat: (ref, sessionId) => revealAgent(ref, sessionId),
  agents: () => state.agents,
  current: () => state.agent,
});

// ---------- agents ----------

async function loadAgents() {
  state.agents = await guard(() => api("Agents"));
  renderAgents();
}

// groupLabels gives every group a distinct two-letter button label: initials
// of its dash-separated words, else its first letter plus a later one.
function groupLabels(groups) {
  const used = new Set();
  const out = new Map();
  for (const g of groups) {
    const letters = g.replace(/[^a-z0-9]/gi, "");
    const words = g.split(/[^a-z0-9]+/i).filter(Boolean);
    const candidates = [words.length > 1 ? words[0][0] + words[1][0] : "", letters.slice(0, 2)];
    for (const ch of letters.slice(1)) candidates.push(letters[0] + ch);
    const label = (candidates.find((c) => c.length === 2 && !used.has(c.toUpperCase())) || letters.slice(0, 2)).toUpperCase();
    used.add(label);
    out.set(g, label);
  }
  return out;
}

// Group buttons: one per pi-bot/group label (agents without one fall back to
// their namespace, which Go fills in), plus AL for everything.
function renderGroups() {
  const counts = new Map();
  for (const a of state.agents) counts.set(a.group, (counts.get(a.group) || 0) + 1);
  const groups = [...counts.keys()].sort();
  if (state.group && !counts.has(state.group)) state.group = "";
  const labels = groupLabels(groups);
  const chip = (g, label, title) =>
    el("button", { class: "group-btn" + (state.group === g ? " active" : ""), title, "aria-pressed": String(state.group === g), onclick: () => {
      state.group = g;
      save("pibot.group", g);
      renderAgents();
    } }, label);
  $("groups").replaceChildren(
    chip("", "AL", `All groups · ${state.agents.length} agents`),
    ...groups.map((g) => chip(g, labels.get(g), `${g} · ${counts.get(g)} agents`)),
  );
}

function renderAgents() {
  renderGroups();
  const q = $("search").value.trim().toLowerCase();
  const list = $("agent-list");
  list.replaceChildren();
  const match = (a) => (!state.group || a.group === state.group) &&
    (!q || a.displayName.toLowerCase().includes(q) || a.ref.name.includes(q) || (a.description || "").toLowerCase().includes(q));
  const item = (a) => {
    const active = state.agent && state.agent.ref.name === a.ref.name && state.agent.ref.namespace === a.ref.namespace;
    // The selection also drives Dashboards → Tools. Re-picking the selected
    // agent there would stop the turn the page is animating, so it's a no-op.
    const pick = () => (active && $("view-dashboards").classList.contains("active")) || selectAgent(a);
    const busy = [...state.turns.values()].some((t) => t.agent && t.agent.name === a.ref.name && t.agent.namespace === a.ref.namespace);
    return el("li", { class: (active ? "active" : "") + (busy ? " running" : ""), title: a.reason || a.description || "", onclick: pick, oncontextmenu: (e) => openMoveMenu(e, a) },
      avatar(a.displayName, a.ready, a.icon, a.mascot),
      el("div", { style: "min-width:0" }, el("div", { class: "name" }, a.displayName, a.pinned ? el("span", { class: "pin", title: "Pinned" }, "★") : null), el("div", { class: "desc muted" }, a.description || a.ref.name)),
      alertBadge(a));
  };
  // One section per group, headed by the group name; pinned agents lead their
  // group (Go already sorts pinned first, then by name).
  const groups = new Map();
  for (const a of state.agents.filter(match)) {
    if (!groups.has(a.group)) groups.set(a.group, []);
    groups.get(a.group).push(a);
  }
  for (const g of [...groups.keys()].sort()) {
    list.append(el("li", { class: "section" }, el("span", {}, g), el("span", { class: "count" }, groups.get(g).length)), ...groups.get(g).map(item));
  }
  if (!groups.size) list.append(el("li", { class: "section" }, "No agents"));
}
$("search").addEventListener("input", renderAgents);

// Right-click an agent to move it to another group (the pi-bot/group label).
// Only agents pi-bot created can move; the rest are shown but disabled.
function openMoveMenu(e, a) {
  e.preventDefault();
  closeMenu();
  const menu = el("div", { class: "menu", role: "menu" });
  const option = (label, attrs) => el("button", { role: "menuitem", ...attrs }, label);
  if (a.mascot) {
    menu.append(option("Change avatar…", a.managed
      ? { onclick: () => openAvatarPicker(e.clientX, e.clientY, a) }
      : { disabled: true, title: "Not created by pi-bot" }), el("div", { class: "menu-sep" }));
  }
  menu.append(el("div", { class: "menu-title" }, `Move ${a.displayName} to`));
  if (!a.managed) {
    menu.append(option("Not created by pi-bot, can't move", { disabled: true }));
  } else {
    const groups = [...new Set(state.agents.map((x) => x.group))].sort();
    for (const g of groups) {
      const here = g === a.group;
      menu.append(option((here ? "✓ " : "") + g, { disabled: here, class: here ? "current" : "", onclick: () => moveAgent(a, g) }));
    }
    const input = el("input", { type: "text", placeholder: "new-group", spellcheck: "false", autocomplete: "off", "aria-label": "New group name" });
    input.addEventListener("keydown", (ev) => {
      if (ev.key === "Enter" && input.value.trim()) moveAgent(a, input.value.trim().toLowerCase());
      ev.stopPropagation();
    });
    menu.append(el("div", { class: "menu-sep" }), el("div", { class: "menu-new" }, input));
  }
  document.body.append(menu);
  // Keep the menu inside the window.
  const r = menu.getBoundingClientRect();
  menu.style.left = Math.min(e.clientX, innerWidth - r.width - 6) + "px";
  menu.style.top = Math.min(e.clientY, innerHeight - r.height - 6) + "px";
  setTimeout(() => {
    document.addEventListener("mousedown", outside, true);
    document.addEventListener("keydown", escape, true);
  });
}

function outside(e) {
  if (!e.target.closest(".menu, #profile-btn")) closeMenu(); // the button toggles its own menu
}
function escape(e) {
  if (e.key === "Escape") closeMenu();
}
function closeMenu() {
  document.querySelector(".menu")?.remove();
  $("profile-btn")?.setAttribute("aria-expanded", "false");
  document.removeEventListener("mousedown", outside, true);
  document.removeEventListener("keydown", escape, true);
}

// The avatar picker (spec 102): one row of shapes in the chosen colour, one
// row of colour swatches, a preview, and Save / Reset to default / Cancel. It
// reuses the menu's outside-click and Esc handling.
let avatarOptions;
async function openAvatarPicker(x, y, a, returnFocus) {
  closeMenu();
  avatarOptions ||= await api("AvatarOptions").catch(() => null);
  closeMenu(); // a menu opened while the options loaded
  if (!avatarOptions) return toast("Could not load avatar options.");
  let [shape, colour] = a.mascot.split("/");
  const preview = el("div", { class: "avatar mascot big picker-preview" });
  // Buttons are built once and updated in place, so keyboard focus survives a pick.
  const radio = (cls, label, value, pick, ...kids) => {
    const b = el("button", { type: "button", class: cls, role: "radio", title: label, "aria-label": label, onclick: () => { pick(value); draw(); } }, ...kids);
    b.dataset.value = value;
    return b;
  };
  const shapeButtons = avatarOptions.shapes.map((s) => radio("picker-shape", s, s, (v) => { shape = v; }));
  const colourButtons = avatarOptions.colours.map((c) => radio(`picker-colour m-${c}`, c, c, (v) => { colour = v; }));
  const shapes = el("div", { class: "picker-row", role: "radiogroup", "aria-label": "Shape" }, shapeButtons);
  const colours = el("div", { class: "picker-row colours", role: "radiogroup", "aria-label": "Colour" }, colourButtons);
  const draw = () => {
    preview.replaceChildren(mascotSVG(`${shape}/${colour}`));
    for (const b of shapeButtons) {
      b.replaceChildren(mascotSVG(`${b.dataset.value}/${colour}`));
      b.classList.toggle("current", b.dataset.value === shape);
      b.setAttribute("aria-checked", String(b.dataset.value === shape));
    }
    for (const b of colourButtons) {
      b.classList.toggle("current", b.dataset.value === colour);
      b.setAttribute("aria-checked", String(b.dataset.value === colour));
    }
  };
  draw();
  const menu = el("div", { class: "menu avatar-picker", role: "dialog", "aria-label": `Avatar for ${a.displayName}` },
    el("div", { class: "menu-title" }, `Avatar for ${a.displayName}`),
    preview, shapes, colours,
    el("div", { class: "picker-actions" },
      el("button", { type: "button", class: "ghost small", onclick: () => saveAvatar(a, "") }, "Reset to default"),
      el("span", { style: "flex:1" }),
      el("button", { type: "button", class: "ghost small", onclick: closeMenu }, "Cancel"),
      el("button", { type: "button", class: "small", onclick: () => saveAvatar(a, `${shape}/${colour}`) }, "Save")));
  document.body.append(menu);
  const r = menu.getBoundingClientRect();
  menu.style.left = Math.max(6, Math.min(x, innerWidth - r.width - 6)) + "px";
  menu.style.top = Math.max(6, Math.min(y, innerHeight - r.height - 6)) + "px";
  (shapeButtons.find((b) => b.dataset.value === shape) || shapeButtons[0])?.focus();
  // Give focus back to what opened the picker when it closes.
  if (returnFocus) new MutationObserver((_, obs) => {
    if (!menu.isConnected) { obs.disconnect(); if (returnFocus.isConnected) returnFocus.focus(); }
  }).observe(document.body, { childList: true });
  setTimeout(() => {
    document.addEventListener("mousedown", outside, true);
    document.addEventListener("keydown", escape, true);
  });
}

async function saveAvatar(a, value) {
  closeMenu();
  try {
    await api("SetAvatar", a.ref.namespace, a.ref.name, value);
    await loadAgents();
    // Redraw the open agent's header and panel with the new object.
    const fresh = state.agents.find((x) => x.ref.name === a.ref.name && x.ref.namespace === a.ref.namespace);
    if (fresh && state.agent && state.agent.ref.name === fresh.ref.name && state.agent.ref.namespace === fresh.ref.namespace) {
      // Same agent: keep the panel's loaded runs, library and toggles.
      if (panel.agent === state.agent) panel.agent = fresh;
      state.agent = fresh;
      $("chat-avatar").replaceWith(Object.assign(avatar(fresh.displayName, fresh.ready, fresh.icon, fresh.mascot), { id: "chat-avatar" }));
      panelAgentChanged();
    }
  } catch (err) {
    toast(String(err?.message || err));
  }
}

async function moveAgent(a, group) {
  closeMenu();
  try {
    await api("MoveAgent", a.ref.namespace, a.ref.name, group);
    toast(`Moved ${a.displayName} to ${group}.`);
    await loadAgents();
  } catch (err) {
    toast(String(err?.message || err));
  }
}

async function selectAgent(a, sessionId) {
  // A running reply goes on in the background (spec 115).
  state.agent = a;
  renderAgents();
  dashboards.agentChanged();
  $("chat-title").textContent = a.displayName;
  $("chat-sub").textContent = [a.description, a.harness && `harness ${a.harness}`, !a.ready && (a.reason || "not ready")].filter(Boolean).join(" · ");
  $("chat-avatar").replaceWith(Object.assign(avatar(a.displayName, a.ready, a.icon, a.mascot), { id: "chat-avatar" }));
  for (const id of ["new-session", "chat-search", "input", "send", "toggle-panel"]) $(id).disabled = false;
  panelAgentChanged();
  // Swap the chat with the header: never leave the previous agent's
  // conversation on screen while this agent's sessions load.
  state.sessions = [];
  state.sessionId = "";
  $("chat-search").value = "";
  $("session-list").replaceChildren(el("li", { class: "session-note muted" }, "Loading…"));
  $("transcript").replaceChildren(el("div", { class: "working" }, el("span", { class: "spinner" }), `Loading ${a.displayName}…`));
  await loadSessions(sessionId);
  if (state.agent === a) $("input").focus();
}

// loadSessions fetches the agent's chats. With open it also shows preferred
// (or the newest chat); without, it only refreshes the list, e.g. to pick up
// the name kagent gives a chat after its first reply.
async function loadSessions(preferred, open = true) {
  const a = state.agent;
  let sessions;
  try {
    sessions = (await guard(() => api("Sessions", a.ref.namespace, a.ref.name))) || [];
  } catch (err) {
    if (state.agent !== a) return;
    state.sessions = [];
    renderSessions();
    if (open) $("transcript").replaceChildren(failed(`Could not load chats: ${err?.message || err}`));
    return;
  }
  if (state.agent !== a) return; // another agent was picked meanwhile
  state.sessions = sessions;
  if (open) await openSession(preferred ?? sessions[0]?.id ?? "");
  else renderSessions();
}

// ---------- chat list ----------

function renderSessions() {
  const q = $("chat-search").value.trim().toLowerCase();
  const list = $("session-list");
  const rows = [...state.sessions];
  // A scheduled run opened from a notification may not be in the list.
  if (state.sessionId && !rows.some((s) => s.id === state.sessionId)) {
    rows.unshift({ id: state.sessionId, name: "Scheduled run", updatedAt: "" });
  }
  const shown = rows.filter((s) => !q || sessionName(s).toLowerCase().includes(q));
  shown.sort((a, b) => (b.updatedAt || "9").localeCompare(a.updatedAt || "9")); // undated (just created) first
  list.replaceChildren();
  // Grouped like kagent's own UI: Today, Yesterday, Older.
  let heading = "";
  for (const s of shown) {
    const h = dayGroup(s.updatedAt);
    if (h !== heading) list.append(el("li", { class: "session-group" }, (heading = h)));
    list.append(sessionItem(s));
  }
  if (!shown.length) list.append(el("li", { class: "session-note muted" }, q ? "No matching chats." : "No chats yet."));
}

const sessionName = (s) => s.name?.trim() || "Untitled";

// title mirrors chat.Title (and kagent's deriveSessionTitle).
function title(text) {
  const r = [...text.trim().split(/\s+/).join(" ")];
  return r.length > 20 ? r.slice(0, 20).join("") + "..." : r.join("");
}

function dayGroup(iso) {
  if (!iso || iso.startsWith("0001")) return "Today";
  const day = (d) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const diff = Math.round((day(new Date()) - day(new Date(iso))) / 86400000);
  return diff <= 0 ? "Today" : diff === 1 ? "Yesterday" : "Older";
}

function sessionItem(s) {
  const del = el("button", { class: "session-delete", title: "Delete chat", "aria-label": "Delete chat" }, "×");
  // Two clicks to delete: the first arms the button for three seconds.
  del.addEventListener("click", async (e) => {
    e.stopPropagation();
    if (!del.classList.contains("armed")) {
      del.classList.add("armed");
      del.textContent = "Delete?";
      setTimeout(() => del.isConnected && (del.classList.remove("armed"), (del.textContent = "×")), 3000);
      return;
    }
    await deleteSession(s.id);
  });
  const cls = "session" + (s.id === state.sessionId ? " active" : "") + (state.turns.has(s.id) ? " running" : "") + (state.unread.has(s.id) ? " unread" : "");
  return el("li", { class: cls, title: sessionName(s), onclick: () => s.id !== state.sessionId && openSession(s.id) },
    el("div", { class: "session-text" }, el("div", { class: "session-name" }, sessionName(s)), el("div", { class: "session-time muted" }, when(s.updatedAt))),
    del);
}

async function deleteSession(id) {
  if (state.turns.has(id)) return toast("Wait until its reply ends, or stop it");
  try {
    await guard(() => api("DeleteSession", id));
  } catch {
    return;
  }
  state.sessions = state.sessions.filter((s) => s.id !== id);
  if (id === state.sessionId) await openSession("");
  else renderSessions();
}

async function openSession(id) {
  state.sessionId = id;
  state.pause = null;
  state.unread.delete(id);
  setBusy(!!state.turn); // Stop and the composer follow the open chat
  composerMode();
  renderSessions();
  renderComputer();
  renderFeedback();
  const box = $("transcript");
  if (!id) {
    box.replaceChildren(intro(state.agent));
    if (state.turn) showTurn(state.turn); // a new chat still being created
    state.queue.forEach((q) => box.append(q.node));
    return;
  }
  box.replaceChildren(el("div", { class: "working" }, el("span", { class: "spinner" }), "Loading conversation…"));
  const a = state.agent;
  const hist = (await guard(() => api("History", a.ref.namespace, a.ref.name, id)).catch(() => null)) || {};
  const msgs = hist.messages || [];
  if (state.sessionId !== id || state.agent !== a) return;
  box.replaceChildren(...(msgs.length ? transcriptNodes(msgs) : [intro(a)]));
  // A chat still paused for a person can be answered after reopening.
  state.pause = box.querySelector(".pause-msg.live");
  for (const t of state.pause?.pauseData.tools || []) {
    const card = toolCardFor(t.callId);
    if (card) setToolState(card, "waiting");
  }
  // A reply still running (spec 115): this app's own, drawn live from here
  // on, or one kagent reports, e.g. after a restart, which is attached.
  if (state.turn) showTurn(state.turn);
  else if (hist.running) startTurn(api("Attach", a.ref.namespace, a.ref.name, id, hist.running), "", true).catch((err) => logUI(`attach failed: ${err}`));
  state.queue.forEach((q) => box.append(q.node));
  composerMode();
  follow.on = true;
  scrollToEnd(box);
  renderMermaid(box);
  if (!state.turn && !hist.running) flushQueue();
}

// showTurn draws a reply that kept running while its chat was closed into
// the reopened chat: a fresh working line, and new bubbles from the next
// events on. The transcript reloads when it ends, so nothing is doubled.
function showTurn(t) {
  const box = $("transcript");
  box.querySelector(":scope > .empty, :scope > .intro")?.remove();
  t.working = el("div", { class: "working" }, el("span", { class: "spinner" }), el("span", { class: "shimmer" }, "Agent working…"));
  box.append(t.working);
  t.parts = new Map();
  t.tools = new Map();
  t.shots = new Set();
  t.groups = [];
  t.group = null;
  t.reattached = true;
  setBusy(true);
}

// intro is an empty chat (OpenBot's conversation intro): who the agent is
// and how to start, over a dot pattern.
function intro(a) {
  return el("div", { class: "intro" },
    (() => { const av = avatar(a.displayName, undefined, a.icon, a.mascot); av.classList.add("big"); return av; })(),
    el("h2", {}, a.displayName),
    a.description ? el("p", { class: "muted" }, a.description) : null,
    el("p", { class: "intro-hint muted" }, `Message  below, or type / for commands.`));
}

$("chat-search").addEventListener("input", renderSessions);
$("new-session").addEventListener("click", () => {
  if (!state.agent || state.turns.has("")) return; // a new chat is still being created
  openSession("");
  $("input").focus();
});

// The chat list can be hidden to give the conversation more room.
function showChats(visible) {
  $("chat-layout").classList.toggle("chats-hidden", !visible);
  $("toggle-chats").setAttribute("aria-expanded", String(visible));
  $("toggle-chats").title = visible ? "Hide chats" : "Show chats";
  save("pibot.chats", visible ? "shown" : "hidden");
}
$("toggle-chats").addEventListener("click", () => showChats($("chat-layout").classList.contains("chats-hidden")));
showChats(load("pibot.chats") !== "hidden");

// ---------- agent panel ----------

// The right-hand panel for the selected agent, modelled on Grok's: Activity
// (recent scheduled runs, upcoming schedules with on/off switches, the chat's
// Substrate "computer" and the agent's runtime) and Library (links and files
// found in its chats). Everything comes from desktop.Service; see panel.go.
const panel = { agent: null, data: null, library: null, kind: "", showAll: {} };
const RUN_STATES = { SUCCEEDED: ["ok", "Succeeded"], FAILED: ["bad", "Failed"], TIMED_OUT: ["warn", "Timed out"], CANCELED: ["muted", "Canceled"], RUNNING: ["run", "Running"], PENDING: ["run", "Pending"] };
const COMPUTER = { READY: "Awake", SUSPENDED: "Asleep: wakes on the next message", CREATING: "Starting…", FAILED: "Failed", DELETING: "Deleting", DELETED: "Deleted" };

function showPanel(open) {
  $("agent-panel").hidden = !open;
  $("chat-layout").classList.toggle("panel-open", open);
  $("toggle-panel").setAttribute("aria-expanded", String(open));
  save("pibot.panel", open ? "open" : "closed");
  if (open) panelAgentChanged();
}
// The agent computer's screen (spec 103) shares the right side with the
// panel: opening it hides the panel, closing it brings the panel back.
let panelBeforeScreen = false;
const screen = createScreen({
  api, toast, load, save, Events,
  beforeOpen: () => {
    showView("agents");
    panelBeforeScreen = !$("agent-panel").hidden;
    $("agent-panel").hidden = true;
    $("chat-layout").classList.remove("panel-open");
    $("toggle-panel").setAttribute("aria-expanded", "false");
  },
  afterClose: () => { if (panelBeforeScreen) showPanel(true); },
});
Events.On("show-agent-computer", () => screen.open());
Events.On("signins", () => renderAgentComputer()); // a sync from Settings or an auto-sync
$("screen-signins").addEventListener("click", syncSignIns);

$("toggle-panel").addEventListener("click", () => {
  if (screen.isOpen()) {
    panelBeforeScreen = false;
    screen.close();
    return showPanel(true);
  }
  showPanel($("agent-panel").hidden);
});
$("close-panel").addEventListener("click", () => showPanel(false));

// Activity · Schedules · Library; the choice is remembered (spec 100).
function showPanelTab(tab) {
  if (!["activity", "schedules", "library"].includes(tab)) tab = "activity";
  document.querySelectorAll(".panel-tabs button").forEach((x) => {
    x.classList.toggle("active", x.dataset.tab === tab);
    x.setAttribute("aria-selected", String(x.dataset.tab === tab));
  });
  for (const t of ["activity", "schedules", "library"]) $("panel-" + t).hidden = t !== tab;
  save("pibot.panelTab", tab);
  if (tab === "library" && panel.agent) loadLibrary();
}
document.querySelectorAll(".panel-tabs button").forEach((b) => b.addEventListener("click", () => showPanelTab(b.dataset.tab)));
showPanelTab(load("pibot.panelTab"));
document.querySelectorAll("#panel-library .chips button").forEach((b) => b.addEventListener("click", () => {
  document.querySelectorAll("#panel-library .chips button").forEach((x) => x.classList.toggle("active", x === b));
  panel.kind = b.dataset.kind;
  renderLibrary();
}));

// panelAgentChanged refreshes the panel for state.agent if it is open.
function panelAgentChanged() {
  const a = state.agent;
  if ($("agent-panel").hidden) return;
  if (!a) {
    $("panel-name").textContent = "No agent selected";
    $("panel-desc").textContent = "Pick an agent to see its runs, schedules and files.";
    return;
  }
  if (panel.agent !== a) {
    panel.agent = a;
    panel.data = panel.library = null;
    panel.showAll = {};
    panel.openSchedule = null;
  }
  const big = avatar(a.displayName, a.ready, a.icon, a.mascot);
  big.id = "panel-avatar";
  big.classList.add("big");
  if (a.mascot && a.managed) {
    big.classList.add("editable");
    big.title = "Change avatar";
    big.setAttribute("role", "button");
    big.setAttribute("tabindex", "0");
    big.setAttribute("aria-label", `Change avatar for ${a.displayName}`);
    const open = () => {
      const r = big.getBoundingClientRect();
      openAvatarPicker(r.left, r.bottom + 6, a, big);
    };
    big.addEventListener("click", open);
    big.addEventListener("keydown", (e) => {
      if (e.key === "Enter" || e.key === " ") { e.preventDefault(); open(); }
    });
  }
  $("panel-avatar").replaceWith(big);
  $("panel-name").textContent = a.displayName;
  $("panel-desc").textContent = a.description || a.ref.name;
  loadActivity();
  if (!$("panel-library").hidden) loadLibrary();
}

// loadActivity draws Activity at once and the Schedules tab when the agent's
// schedules and runs arrive (one AgentPanel call feeds it).
async function loadActivity() {
  const a = panel.agent;
  renderActivity();
  if (!panel.data) {
    $("panel-schedules").replaceChildren(el("div", { class: "working" }, el("span", { class: "spinner" }), "Loading schedules…"));
    $("schedules-count").hidden = true;
  }
  const data = await api("AgentPanel", a.ref.namespace, a.ref.name).catch((err) => ({ error: String(err?.message || err) }));
  if (panel.agent !== a) return;
  panel.data = data;
  renderSchedules();
}

function section(title, ...children) {
  return el("section", { class: "panel-section" }, el("h3", {}, title), ...children);
}

// limited shows the first five rows of a list with a "Show more" toggle.
function limited(key, rows) {
  const card = el("div", { class: "panel-card" });
  const all = panel.showAll[key];
  card.append(...(all ? rows : rows.slice(0, 5)));
  if (rows.length > 5) {
    const more = el("button", { class: "show-more", type: "button" }, all ? "Show less" : `Show more (${rows.length - 5})`);
    more.addEventListener("click", () => {
      panel.showAll[key] = !all;
      renderSchedules(); // runs and upcoming live in the Schedules tab
    });
    card.append(more);
  }
  return card;
}

// renderActivity is the agent's runtime: the chat's actor, the agent computer
// card, runtime/model/tools/status/revision and its instructions.
function renderActivity() {
  const a = panel.agent;
  const info = el("dl", { class: "panel-info" },
    el("dt", {}, "Runs on"), el("dd", {}, a.harness || "—"),
    el("dt", {}, "Model"), el("dd", {}, a.model || a.modelConfig || "—",
      a.model && a.modelConfig ? el("span", { class: "muted" }, ` · ${a.modelConfig}`) : null),
    el("dt", {}, "Tools"), el("dd", {}, a.tools?.length ? a.tools.join(", ") : "none"),
    el("dt", {}, "Status"), el("dd", {}, a.ready ? "Ready" : a.reason || "Not ready"),
    el("dt", {}, "Revision"), el("dd", { class: "mono", title: a.revision || "" }, a.revision ? a.revision.slice(0, 12) : "—"));
  const instructions = a.instructions
    ? el("details", { class: "panel-instructions" }, el("summary", {}, "Instructions"), el("div", { class: "instructions-text" }, a.instructions))
    : null;
  $("panel-activity").replaceChildren(
    section("Computer", el("div", { id: "computer", class: "panel-card" }), el("div", { id: "feedback", class: "panel-card feedback", hidden: true }), agentComputerCard(a),
      el("div", { class: "panel-card" }, info, instructions)));
  renderComputer();
  renderFeedback();
}

// ---------- chat rating (spec 105) ----------

// Ratings sent in this run, by session id: { up, at }. Langfuse keeps the
// real record; after a restart the row starts neutral and a new rating
// replaces the old score (same id).
const rated = new Map();

// lastFailure is the text of the newest failed reply in the transcript, the
// error a 👎 report attaches.
function lastFailure() {
  const all = $("transcript").querySelectorAll(".msg.failed .bubble");
  return all.length ? all[all.length - 1].textContent.trim() : "";
}

// reportButton is "Report this chat", next to Checkpoint and Clone chat. It
// opens the rating form below the card; after a report it reads "Reported 👍".
function reportButton(id) {
  const done = rated.get(id);
  const b = el("button", { class: "ghost small", type: "button", "aria-expanded": String(!!$("feedback")?.querySelector("form")), title: done ? `Reported ${when(done.at)}; report again to replace it` : "Rate this chat 👍 or 👎, with an optional comment" },
    done ? `Reported ${done.up ? "👍" : "👎"}` : "Report this chat");
  b.addEventListener("click", () => renderFeedback(!$("feedback")?.querySelector("form")));
  api("Settings").then((st) => {
    if (st.langfuseKeySet) return;
    b.disabled = true;
    b.title = "Set up Langfuse in Settings to report chats";
  }).catch(() => {});
  return b;
}

// renderFeedback opens the rating form (👍 or 👎, an optional comment) below
// the Computer card, or closes it.
function renderFeedback(open, pick) {
  const box = $("feedback");
  if (!box) return;
  const a = panel.agent;
  const id = state.agent === a ? state.sessionId : "";
  document.querySelectorAll("#computer .computer-actions button[aria-expanded]").forEach((b) => b.setAttribute("aria-expanded", String(!!(open && id))));
  if (!open || !id) {
    box.hidden = true;
    box.replaceChildren();
    return;
  }
  box.hidden = false;
  const err = lastFailure();
  const ref = (err.match(/ref:\s*([0-9a-fA-F-]{8,})/) || [])[1];
  const comment = el("textarea", { class: "feedback-comment", rows: "2", maxlength: "2000", placeholder: pick === undefined ? "Comment (optional)" : pick ? "What went well? (optional)" : "What went wrong? (optional)" });
  const thumb = (up) => {
    const b = el("button", { class: "ghost small thumb" + (pick === up ? " on" : ""), type: "button", "aria-pressed": String(pick === up) }, up ? "👍 Went well" : "👎 Went wrong");
    b.addEventListener("click", () => {
      const text = comment.value;
      renderFeedback(true, up);
      const c = $("feedback").querySelector("textarea");
      c.value = text;
      c.focus();
    });
    return b;
  };
  const send = el("button", { class: "small", type: "submit", disabled: pick === undefined, title: pick === undefined ? "Pick 👍 or 👎 first" : "" }, "Send");
  const cancel = el("button", { class: "ghost small", type: "button" }, "Cancel");
  const submit = async () => {
    if (pick === undefined) return;
    send.disabled = cancel.disabled = true;
    try {
      await api("ReportSession", a.ref.namespace, a.ref.name, id, pick, comment.value, err);
      rated.set(id, { up: pick, at: new Date().toISOString() });
      toast(`Reported ${pick ? "👍" : "👎"} for this chat`);
      renderFeedback(false);
      renderComputer(); // the button now reads "Reported …"
    } catch (e) {
      toast(String(e?.message || e));
      send.disabled = cancel.disabled = false;
    }
  };
  const form = el("form", { class: "feedback-form" },
    el("div", { class: "feedback-head" }, el("span", { class: "feedback-label" }, "Report this chat"), el("span", { class: "spacer" }), thumb(true), thumb(false)),
    comment,
    err ? el("p", { class: "muted feedback-note" }, ref ? `Attached: the error and its ref ${ref.slice(0, 8)}…` : "Attached: the error shown in this chat") : null,
    el("div", { class: "feedback-actions" }, el("span", { class: "spacer" }), cancel, send));
  form.addEventListener("submit", (e) => { e.preventDefault(); submit(); });
  cancel.addEventListener("click", () => renderFeedback(false));
  form.addEventListener("keydown", (e) => {
    if (e.key === "Escape") { e.preventDefault(); e.stopPropagation(); renderFeedback(false); }
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) { e.preventDefault(); submit(); }
  });
  box.replaceChildren(form);
  if (pick === undefined) form.querySelector(".thumb").focus();
}

// renderSchedules is the Schedules tab (spec 100): the agent's schedules, each
// expandable to its cron, prompt and Run now, then its recent runs.
function renderSchedules() {
  const d = panel.data || {};
  const box = $("panel-schedules");
  const count = (d.upcoming || []).length;
  $("schedules-count").hidden = !count;
  $("schedules-count").textContent = count || "";
  if (d.error) {
    box.replaceChildren(failed(`Could not load schedules: ${d.error}`));
    return;
  }
  const runs = (d.runs || []).map((r) => {
    const [tone, label] = RUN_STATES[r.state] || ["muted", r.state || "Unknown"];
    return el("button", { class: "panel-row", type: "button", disabled: !r.sessionId, title: r.failure || "Open this run", onclick: () => r.sessionId && openSession(r.sessionId) },
      el("span", { class: "state-dot " + tone }),
      el("span", { class: "row-text" }, el("span", { class: "row-title" }, r.schedule), el("span", { class: "row-sub" }, `${label}${r.manual ? " · run now" : ""} · ${when(r.at)}`)),
      el("span", { class: "chevron", "aria-hidden": "true" }, "›"));
  });
  const upcoming = (d.upcoming || []).map((u) => {
    const sw = el("input", { type: "checkbox", class: "switch", role: "switch", "aria-label": `${u.name} enabled`, title: u.paused ? "Paused: turn on" : "Active: pause" });
    sw.checked = !u.paused;
    sw.addEventListener("change", async () => {
      sw.disabled = true;
      try {
        await api("SetPaused", u.id, !sw.checked);
        u.paused = !sw.checked;
        renderSchedules();
        loadActivity(); // a resumed schedule gets its next run from kagent
      } catch (err) {
        sw.checked = !sw.checked;
        toast(String(err?.message || err));
      } finally {
        sw.disabled = false;
      }
    });
    const next = !u.paused && u.nextRun && !u.nextRun.startsWith("0001") ? ` · next ${when(u.nextRun)}` : u.paused ? " · paused" : "";
    const open = panel.openSchedule === u.id;
    // Click the row to see the cron, the prompt and Run now (one open at a time).
    const head = el("button", {
      class: "row-text schedule-toggle", type: "button", "aria-expanded": String(open), title: open ? "Hide details" : "Show cron, prompt and Run now",
      onclick: () => { panel.openSchedule = open ? null : u.id; renderSchedules(); },
    }, el("span", { class: "row-title" }, u.name), el("span", { class: "row-sub" }, `${u.when} (${u.timeZone})${next}`));
    const row = el("div", { class: "panel-row" + (u.paused ? " paused" : "") + (open ? " expanded" : "") },
      el("span", { class: "clock", "aria-hidden": "true" }, "◷"), head, sw);
    if (!open) return row;
    const prompt = el("div", { class: "schedule-prompt clamped" }, u.prompt || "(no prompt)");
    const more = el("button", { class: "linkish", type: "button", onclick: () => { prompt.classList.remove("clamped"); more.remove(); } }, "Show all");
    const run = el("button", { class: "small", type: "button" }, "Run now");
    run.addEventListener("click", async () => {
      run.disabled = true;
      run.textContent = "Starting…";
      try {
        await api("RunNow", u.id);
        toast(`Started ${u.name}.`);
        await loadActivity();
      } catch (err) {
        toast(String(err?.message || err));
        run.disabled = false;
        run.textContent = "Run now";
      }
    });
    return el("div", { class: "schedule-item" }, row,
      el("div", { class: "schedule-detail" },
        el("div", { class: "mono schedule-cron" }, `${u.cron} · ${u.timeZone || "UTC"}`),
        prompt, (u.prompt || "").split("\n").length > 6 || (u.prompt || "").length > 400 ? more : null,
        el("div", { class: "schedule-actions" }, run)));
  });
  const alerts = agentAlerts(panel.agent.ref).map((al) => {
    const [tone] = RUN_STATES[al.state] || ["muted"];
    const read = al.read ? null : el("button", { class: "small ghost", type: "button", title: "Mark read", onclick: async (e) => {
      e.stopPropagation();
      await api("MarkRead", al.id); // emits "alerts", which redraws
    } }, "Mark read");
    return el("div", { class: "panel-row alert-row" + (al.read ? " read" : "") },
      el("span", { class: "state-dot " + tone }),
      el("button", { class: "row-text schedule-toggle", type: "button", disabled: !al.sessionId, title: al.summary || "Open this run", onclick: async () => {
        api("MarkRead", al.id);
        openSession(al.sessionId);
      } }, el("span", { class: "row-title" }, al.schedule), el("span", { class: "row-sub" }, `${(RUN_STATES[al.state] || [, al.state])[1]} · ${when(al.at)}${al.summary ? " · " + al.summary : ""}`)),
      read);
  });
  box.replaceChildren(
    ...(alerts.length ? [section("Alerts", limited("alerts", alerts))] : []),
    section("Upcoming", upcoming.length ? limited("upcoming", upcoming) : el("p", { class: "muted panel-empty" }, "No schedules.")),
    section("Recent runs", runs.length ? limited("runs", runs) : el("p", { class: "muted panel-empty" }, "No scheduled runs yet.")));
}

// agentComputerCard links the shared desktop (mcp-desktop) for agents that
// use it: watch what the agent does, or take control.
function agentComputerCard(a) {
  if (!a.tools?.includes("mcp-desktop")) return null;
  const open = el("button", { class: "small", type: "button", title: "Watch the screen or take control, beside the chat" }, "Open screen");
  open.addEventListener("click", () => screen.open());
  const shell = el("button", { class: "small", type: "button", title: "A shell on the agent computer, beside the chat" }, "Terminal");
  shell.addEventListener("click", () => screen.open("terminal"));
  const browser = el("button", { class: "ghost small", type: "button", title: "Open the viewer in your browser instead", "aria-label": "Open in browser" }, "↗");
  browser.addEventListener("click", openAgentComputerInBrowser);
  const sub = el("span", { class: "row-sub", id: "agent-computer-state" }, "Shared desktop · checking…");
  const toggle = el("button", { class: "ghost small", type: "button", id: "agent-computer-toggle", hidden: "" }, "Sleep");
  toggle.addEventListener("click", toggleAgentComputer);
  const card = el("div", { class: "panel-card" }, el("div", { class: "computer-row", id: "agent-computer-row" },
    el("span", { class: "row-text" }, el("span", { class: "row-title" }, "Agent computer"), sub)),
    el("div", { class: "computer-actions" }, toggle, open, shell, browser),
    signedInLine());
  queueMicrotask(renderAgentComputer);
  return card;
}

// The agent computer runs in a Substrate sandbox (deploy/agent-computer.yaml):
// asleep (suspended after idle minutes) until an agent or viewer uses it.
const AGENT_COMPUTER = {
  awake: ["Awake · shared desktop", "state-ready", "Sleep"],
  asleep: ["Asleep · wakes when an agent or viewer uses it", "state-asleep", "Wake"],
  starting: ["Starting…", "", ""],
  missing: ["Not started · the first use creates it", "", "Wake"],
  failed: ["Crashed · Wake starts a fresh one", "state-failed", "Wake"],
};

function showAgentComputer(st, error) {
  const sub = $("agent-computer-state"), row = $("agent-computer-row"), toggle = $("agent-computer-toggle");
  if (!sub) return;
  if (error) {
    sub.textContent = "Shared desktop · status unknown";
    sub.title = error;
    row.className = "computer-row";
    toggle.hidden = true;
    return;
  }
  const [text, cls, action] = AGENT_COMPUTER[st.state] || [st.state, "", ""];
  sub.textContent = text;
  sub.title = st.sandboxId ? `Sandbox ${st.sandboxId} · ${st.runtimeState} · sleeps after ${st.idleSleep} idle` : "";
  row.className = "computer-row " + cls;
  toggle.textContent = action;
  toggle.hidden = !action;
  toggle.dataset.action = action;
}

// Sign-ins (spec 108): the sites the agent computer's browser holds cookies
// for, and ↻ to copy the ticked ones from the Mac's Chrome again. The list
// comes from desktop-gw, so it's read only while the computer is awake.
// It folds like Instructions: the summary names the first sites, the body all.
function signedInLine() {
  const sync = el("button", { class: "ghost small", type: "button", id: "card-signins", title: "Copy the sign-ins picked in Settings from Chrome to the agent computer", "aria-label": "Sync sign-ins" }, "↻");
  sync.addEventListener("click", (e) => {
    e.preventDefault(); // a button in the summary would also fold the list
    syncSignIns();
  });
  return el("details", { class: "panel-instructions signed-in", id: "signed-in", hidden: "" },
    el("summary", {}, el("span", { id: "signed-in-text" }), sync),
    el("div", { class: "instructions-text", id: "signed-in-list" }));
}

async function renderSignedIn(awake) {
  const line = $("signed-in"), text = $("signed-in-text"), list = $("signed-in-list");
  if (!line) return;
  if (!awake) {
    line.hidden = true;
    return;
  }
  try {
    const sites = await api("AgentComputerSignIns");
    const names = sites.map((s) => s.site);
    text.textContent = names.length ? "Signed in: " + names.slice(0, 2).join(", ") + (names.length > 2 ? ", +" + (names.length - 2) : "") : "Signed in: none";
    text.title = names.join(", ");
    list.textContent = names.length ? names.join("\n") : "No sites. Pick them in Settings → Sign-ins.";
  } catch (err) {
    text.textContent = "Sign-ins: unavailable";
    text.title = String(err?.message || err);
    list.textContent = text.title;
  }
  line.hidden = false;
}

// syncSignIns is shared by the card and the screen pane's ↻.
async function syncSignIns() {
  const buttons = document.querySelectorAll("#card-signins, #screen-signins");
  buttons.forEach((b) => (b.disabled = true));
  try {
    const r = await api("SyncSignIns");
    const failed = r.failed?.length ? " · failed: " + r.failed.map((f) => f.site).join(", ") : "";
    toast(`Synced ${r.cookies} cookies for ${r.sites.length} sites${failed}`);
  } catch (err) {
    const msg = String(err?.message || err);
    toast(msg);
    if (/tick at least one site/.test(msg)) Events.Emit("open-settings");
  } finally {
    buttons.forEach((b) => (b.disabled = false));
    renderAgentComputer();
  }
}

async function renderAgentComputer() {
  if (!$("agent-computer-state")) return;
  try {
    const st = await api("AgentComputerStatus");
    showAgentComputer(st);
    renderSignedIn(st.state === "awake");
  } catch (err) {
    showAgentComputer(null, String(err?.message || err));
    renderSignedIn(false);
  }
}

async function toggleAgentComputer() {
  const toggle = $("agent-computer-toggle");
  const wake = toggle.dataset.action === "Wake";
  toggle.disabled = true;
  $("agent-computer-state").textContent = wake ? "Waking…" : "Going to sleep…";
  try {
    const st = await api(wake ? "WakeAgentComputer" : "SleepAgentComputer");
    showAgentComputer(st);
    renderSignedIn(st.state === "awake");
  } catch (err) {
    toast(String(err?.message || err));
    renderAgentComputer();
  } finally {
    toggle.disabled = false;
  }
}

// Go opens the link (and Settings when there's no token), so the token
// never reaches the webview.
function openAgentComputerInBrowser() {
  Events.Emit("browser-agent-computer");
}

// renderComputer shows the Substrate actor behind the open chat: awake
// (running) or asleep (snapshotted by Substrate when idle). The controller
// on k3s does not implement SuspendSession/ResumeSession, so there is no
// sleep/wake button; a new message wakes a sleeping chat.
async function renderComputer() {
  const box = $("computer");
  if (!box || $("agent-panel").hidden) return;
  const id = state.sessionId;
  const row = (status, cls) => el("div", { class: "computer-row " + (cls || "") },
    el("span", { class: "row-text" }, el("span", { class: "row-title" }, "This chat's sandbox"), el("span", { class: "row-sub" }, status)));
  if (!id) {
    box.replaceChildren(row("No chat open. Each chat runs in its own Substrate actor."));
    return;
  }
  box.replaceChildren(row("Checking…"));
  const c = await api("SessionComputer", id).catch((err) => ({ error: String(err?.message || err) }));
  if (state.sessionId !== id || !box.isConnected) return;
  if (c.error) {
    box.replaceChildren(row(`Unknown (${c.error})`), el("div", { class: "computer-actions" }, reportButton(id)));
    return;
  }
  const latest = c.checkpoints?.[0];
  const saved = c.checkpoints?.length
    ? `${c.checkpoints.length} checkpoint${c.checkpoints.length > 1 ? "s" : ""} · latest ${when(latest.createdAt)}`
    : "No checkpoints yet";
  const checkpoint = el("button", { class: "ghost small", type: "button", title: "Save this chat at its latest turn: transcript and sandbox snapshot" }, "Checkpoint");
  checkpoint.addEventListener("click", () => sessionAction(checkpoint, "Saving checkpoint…", async () => {
    await api("CheckpointSession", state.agent.ref.namespace, state.agent.ref.name, id);
    toast("Checkpoint saved");
    renderComputer();
  }));
  const clone = el("button", { class: "ghost small", type: "button", title: "Start a new chat from where this one is now, in its own sandbox" }, "Clone chat");
  clone.addEventListener("click", () => sessionAction(clone, "Cloning…", async () => {
    const name = state.sessions.find((s) => s.id === id)?.name || "";
    const fork = await api("CloneSession", state.agent.ref.namespace, state.agent.ref.name, id, name);
    toast("Chat cloned");
    await loadSessions(fork);
  }));
  const busy = !$("stop").hidden; // a reply is streaming (setBusy)
  checkpoint.disabled = clone.disabled = busy;
  if (busy) checkpoint.title = clone.title = "Wait until the agent finishes its reply";
  // The actor id sits on its own line under the label; a click copies it.
  const actor = el("code", { class: "mono", title: "Substrate actor" }, c.actor || "—");
  if (c.actor) {
    actor.classList.add("copyable");
    actor.title = "Substrate actor · click to copy";
    actor.addEventListener("click", async () => {
      try {
        await navigator.clipboard.writeText(c.actor);
        toast("Sandbox ID copied");
      } catch (err) {
        toast(`Could not copy: ${err?.message || err}`);
      }
    });
  }
  box.replaceChildren(
    row(COMPUTER[c.state] || c.state, "state-" + (c.state || "").toLowerCase()),
    el("div", { class: "computer-detail stacked" }, el("span", { class: "muted" }, "Sandbox"), actor),
    el("div", { class: "computer-detail muted" }, saved),
    el("div", { class: "computer-actions" }, checkpoint, clone, reportButton(id)));
}

// sessionAction runs a checkpoint or clone with the button busy.
async function sessionAction(button, busyText, fn) {
  const label = button.textContent;
  button.disabled = true;
  button.textContent = busyText;
  try {
    await fn();
  } catch (err) {
    toast(String(err?.message || err));
  } finally {
    button.disabled = false;
    button.textContent = label;
  }
}

async function loadLibrary() {
  const a = panel.agent;
  if (!a) return;
  if (panel.library) return renderLibrary();
  $("library-list").replaceChildren(el("div", { class: "working" }, el("span", { class: "spinner" }), "Collecting links and files from recent chats…"));
  const items = await api("Library", a.ref.namespace, a.ref.name).catch((err) => ({ error: String(err?.message || err) }));
  if (panel.agent !== a) return;
  panel.library = items;
  renderLibrary();
}

const KIND_ICON = { link: "↗", file: "▤", media: "▣" }; // plain symbols: emoji fonts vary by OS

function renderLibrary() {
  const box = $("library-list");
  const items = panel.library;
  if (!items) return;
  if (items.error) {
    box.replaceChildren(failed(`Could not load the library: ${items.error}`));
    return;
  }
  const shown = items.filter((it) => !panel.kind || it.kind === panel.kind);
  if (!shown.length) {
    box.replaceChildren(el("p", { class: "muted panel-empty" }, panel.kind ? "Nothing of this kind in recent chats." : "No links or files in recent chats."));
    return;
  }
  const weekAgo = Date.now() - 7 * 86400000;
  const groups = [["This week", shown.filter((it) => new Date(it.at) >= weekAgo)], ["Older", shown.filter((it) => new Date(it.at) < weekAgo)]];
  box.replaceChildren(...groups.filter(([, list]) => list.length).map(([title, list]) => section(title, el("div", { class: "panel-card" }, ...list.map(libraryRow)))));
}

function libraryRow(it) {
  const sub = [it.path && it.path !== it.name ? it.path : "", it.chat ? `in “${it.chat}”` : "", it.via && it.via !== "mentioned" ? `via ${it.via}` : "", it.image ? when(it.at) : ""].filter(Boolean).join(" · ");
  const image = it.image && /^data:image\/(png|jpeg|gif|webp);base64,/.test(it.image) ? it.image : "";
  return el("button", {
    class: "panel-row" + (image ? " has-thumb" : ""), type: "button",
    title: image ? "Show the screenshot" : it.url ? `Open ${it.url}` : "Open the chat where this appeared",
    onclick: () => (image ? openLightbox(image, `${it.name} · ${it.chat || ""}`) : /^https?:\/\//i.test(it.url || "") ? Browser.OpenURL(it.url) : openSession(it.sessionId)),
  },
  image ? el("img", { class: "thumb", src: image, alt: "", loading: "lazy" }) : el("span", { class: "kind-icon", "aria-hidden": "true" }, KIND_ICON[it.kind] || "•"),
  el("span", { class: "row-text" }, el("span", { class: "row-title" }, it.name), el("span", { class: "row-sub" }, sub)),
  el("span", { class: "chevron", "aria-hidden": "true" }, "›"));
}

// ---------- diagrams ----------

// Mermaid is vendored (vendor/README.md) and loaded on first use, so the
// 5 MB script costs nothing until a reply contains a diagram. securityLevel
// "strict" sanitizes labels and disables click handlers: agent output is
// untrusted, like the Markdown it came in.
let mermaidLoad;
function loadMermaid() {
  mermaidLoad ||= new Promise((resolve, reject) => {
    const script = el("script", { src: "/vendor/mermaid.min.js" });
    script.onload = () => resolve(globalThis.mermaid);
    script.onerror = () => {
      mermaidLoad = null;
      reject(new Error("could not load the diagram renderer"));
    };
    document.head.append(script);
  });
  return mermaidLoad;
}

let diagramSeq = 0;

// Zoom steps for a diagram, relative to its natural (viewBox) size. "Fit"
// is the default: the diagram shrinks to the bubble width and never grows.
const ZOOM_STEPS = [0.25, 0.5, 0.75, 1, 1.25, 1.5, 2, 2.5, 3, 4];

function zoomControls(figure) {
  let zoom = 0; // 0 = fit
  const out = el("button", { class: "ghost small", type: "button", title: "Zoom out", "aria-label": "Zoom out" }, "−");
  const level = el("button", { class: "ghost small diagram-zoom", type: "button", title: "Fit to width" }, "Fit");
  const zin = el("button", { class: "ghost small", type: "button", title: "Zoom in", "aria-label": "Zoom in" }, "+");
  const apply = () => {
    const svg = figure.querySelector(".diagram-svg svg");
    if (!svg) return;
    const natural = svg.viewBox?.baseVal?.width || svg.getBoundingClientRect().width;
    figure.classList.toggle("zoomed", zoom > 0);
    svg.style.maxWidth = zoom ? "none" : "";
    svg.style.width = zoom ? `${Math.round(natural * zoom)}px` : "";
    level.textContent = zoom ? `${Math.round(zoom * 100)}%` : "Fit";
    level.title = zoom ? "Back to fit" : "Fit to width";
  };
  // From "fit", step from the scale the diagram is actually shown at.
  const current = () => {
    if (zoom) return zoom;
    const svg = figure.querySelector(".diagram-svg svg");
    const natural = svg?.viewBox?.baseVal?.width;
    return natural ? svg.getBoundingClientRect().width / natural : 1;
  };
  out.addEventListener("click", () => {
    const z = current();
    zoom = [...ZOOM_STEPS].reverse().find((s) => s < z - 0.01) ?? ZOOM_STEPS[0];
    apply();
  });
  zin.addEventListener("click", () => {
    const z = current();
    zoom = ZOOM_STEPS.find((s) => s > z + 0.01) ?? ZOOM_STEPS.at(-1);
    apply();
  });
  level.addEventListener("click", () => {
    zoom = 0;
    apply();
  });
  return [out, level, zin];
}

// renderMermaid replaces each finished ```mermaid block under root with its
// diagram. A block that does not parse stays as code. Live replies call it
// only once the turn is done, so half-written diagrams never flash errors.
async function renderMermaid(root) {
  const blocks = [...root.querySelectorAll("pre > code.language-mermaid")];
  if (!blocks.length) return;
  let mermaid;
  try {
    mermaid = await loadMermaid();
    // The palette follows the theme in use now (spec 117).
    mermaid.initialize({ startOnLoad: false, securityLevel: "strict", theme: isDark() ? "dark" : "default" });
  } catch (err) {
    logUI(err.message);
    return;
  }
  for (const code of blocks) {
    const pre = code.parentElement;
    if (!pre.isConnected) continue;
    const source = code.textContent;
    const id = `diagram-${++diagramSeq}`;
    try {
      if (!(await mermaid.parse(source, { suppressErrors: true }))) throw new Error("not valid Mermaid");
      const { svg } = await mermaid.render(id, source);
      if (!pre.isConnected) continue;
      const figure = el("figure", { class: "diagram", title: "Mermaid diagram" }, el("div", { class: "diagram-svg", html: svg }));
      const toggle = el("button", { class: "ghost small", type: "button", title: "Show the Mermaid source" }, "Source");
      toggle.addEventListener("click", () => {
        const showSource = figure.classList.toggle("show-source");
        toggle.textContent = showSource ? "Diagram" : "Source";
      });
      figure.prepend(el("div", { class: "diagram-tools" }, ...zoomControls(figure), toggle));
      figure.append(pre.cloneNode(true));
      pre.replaceWith(figure);
    } catch (err) {
      pre.classList.add("diagram-error");
      pre.title = `Diagram not rendered: ${err?.message || err}`;
    } finally {
      document.getElementById("d" + id)?.remove(); // mermaid's scratch node on failure
    }
  }
}

function messageNode(m, last) {
  if (m.role === "pause") return pauseCard(m.pause, last);
  if (m.thought) return thoughtNode(m.html, m.author, m.time);
  const node = bubble(m.role, m.role === "user" ? m.text : m.html, m.author, m.time, m.role === "user" ? "" : m.text);
  const files = (m.files || []).filter((f) => f.text).map((f) => fileChip({ name: f.name || "file.md", path: "", text: f.text }));
  if (files.length) node.querySelector(".bubble").after(el("div", { class: "file-chips" }, ...files));
  return node;
}

// duration reads like CopilotKit's work summary: "9s", "1m 5s".
function duration(ms) {
  const s = Math.max(0, Math.round(ms / 1000));
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`;
}

// thoughtNode is the model's thinking (A2A thought parts), kept apart from
// the reply. Live, it streams open under a shimmering "Thinking…"; when the
// turn ends it reads "Thought for 12s" and closes, unless the user opened or
// closed it meanwhile (CopilotKit's CopilotChatReasoningMessage). pi-go also
// streams its live tool transcript as thoughts; the tool card shows the same
// call properly.
function thoughtNode(html, author, time, live) {
  const meta = el("div", { class: "meta" });
  meta.append(el("span", { class: "author", style: author ? `color:hsl(${hue(author)} 55% 50%)` : "" }, author || "Agent"));
  if (time) meta.append(el("span", {}, when(time)));
  const summary = el("summary", {}, el("span", { class: live ? "shimmer" : "" }, live ? "Thinking…" : "Thought"));
  const details = el("details", { class: "thought" + (live ? " live" : ""), open: live }, summary, el("div", { class: "thought-body", html: html || "" }));
  const node = el("div", { class: "msg agent thought-msg" }, meta, details);
  if (live) {
    node.dataset.started = node.dataset.last = String(Date.now());
    summary.addEventListener("click", () => (node.dataset.touched = "1"));
  }
  return node;
}

// finishThought ends a live thought: its time, then closed unless touched.
function finishThought(node) {
  const details = node.querySelector("details.thought.live");
  if (!details) return;
  details.classList.remove("live");
  details.querySelector("summary").replaceChildren(`Thought for ${duration(node.dataset.last - node.dataset.started)}`);
  if (!node.dataset.touched) details.open = false;
}

// transcriptNodes renders stored messages. Consecutive tool calls fold into
// one collapsed "Used N tools" group; a tool result with images (screenshots
// from the agent computer) is shown right after it as its own preview, which
// also starts a new group for any later calls.
function transcriptNodes(msgs) {
  const out = [];
  let group = null;
  for (const [i, m] of msgs.entries()) {
    if (m.role !== "tool") {
      group = null;
      out.push(messageNode(m, i === msgs.length - 1));
      continue;
    }
    if (!group) out.push((group = toolGroup(m.author, m.time)));
    group.querySelector(".tool-group-body").append(toolCard(m.tool));
    const file = markdownFile(m.tool);
    if (file) out.push(fileNode(file, m.author, m.time));
    if (m.tool.images?.length) out.push(shotPreview(m.tool, m.author, m.time));
    if (file || m.tool.images?.length) group = null;
  }
  out.filter((n) => n.classList.contains("tool-group-msg")).forEach((g) => updateGroup(g));
  return out;
}

// toolGroup is a collapsed run of tool calls. In a live turn it is timed
// (CopilotKit's work summary): "Working 4s · read_file src/app.ts" while it
// grows, "Worked for 9s · 3 tools · 1 failed" once reply text or the end of
// the turn closes it. Groups from history have no timing: "Used 3 tools".
function toolGroup(author, time, live) {
  const meta = el("div", { class: "meta" });
  if (author) meta.append(el("span", { class: "author", style: `color:hsl(${hue(author)} 55% 50%)` }, author));
  if (time) meta.append(el("span", {}, when(time)));
  const details = el("details", { class: "tool-group" },
    el("summary", {}, el("span", { class: "spinner" }), el("span", { class: "group-label" }, "Working…"), el("span", { class: "group-names" })),
    el("div", { class: "tool-group-body" }));
  const node = el("div", { class: "msg agent tool-group-msg" }, meta, details);
  if (live) node.dataset.started = String(Date.now());
  return node;
}

// closeGroup ends a live group's clock.
function closeGroup(node) {
  if (node && node.dataset.started && !node.dataset.ended) {
    node.dataset.ended = String(Date.now());
    updateGroup(node);
  }
}

function updateGroup(node) {
  const cards = [...node.querySelectorAll("details.tool")];
  const count = (s) => cards.filter((c) => c.dataset.state === s).length;
  const live = !!node.dataset.started && !node.dataset.ended;
  const n = cards.length;
  node.classList.toggle("running", live);
  const label = node.querySelector(".group-label");
  const names = node.querySelector(".group-names");
  if (live) {
    // The call running now, else the latest one.
    const cur = cards.filter((c) => c.dataset.state === "running").at(-1) || cards.at(-1);
    label.textContent = `Working ${duration(Date.now() - node.dataset.started)} ·`;
    names.textContent = cur ? `${cur.querySelector(".tool-name").textContent} ${cur.querySelector(".tool-summary").textContent}`.trim() : "";
    return;
  }
  const extra = [count("error") && `${count("error")} failed`, count("stopped") && `${count("stopped")} stopped`].filter(Boolean);
  label.textContent = [
    (node.dataset.started ? `Worked for ${duration(node.dataset.ended - node.dataset.started)} · ` : "Used ") + `${n} ${n === 1 ? "tool" : "tools"}`,
    ...extra,
  ].join(" · ");
  // "run_command ×2, read_file +1", as CopilotKit's group header.
  const tally = new Map();
  for (const c of cards) {
    const name = c.querySelector(".tool-name").textContent;
    tally.set(name, (tally.get(name) || 0) + 1);
  }
  const top = [...tally].slice(0, 3).map(([name, k]) => (k > 1 ? `${name} ×${k}` : name));
  names.textContent = top.join(", ") + (tally.size > 3 ? ` +${tally.size - 3}` : "");
}

const IMAGE_TYPES = /^image\/(png|jpeg|gif|webp)$/;

// shotPreview shows the images a tool returned (agent-computer screenshots)
// outside the collapsed group, so they're visible at a glance.
function shotPreview(tool, author, time) {
  const meta = el("div", { class: "meta" });
  meta.append(el("span", { class: "author" }, `Screenshot · ${tool.name}`));
  if (time) meta.append(el("span", {}, when(time)));
  const figs = (tool.images || []).filter((img) => IMAGE_TYPES.test(img.mediaType)).map((img, i, all) => {
    const src = `data:${img.mediaType};base64,${img.data}`;
    const caption = `${tool.name}${all.length > 1 ? ` (${i + 1}/${all.length})` : ""}`;
    const im = el("img", { src, alt: `Screenshot from ${caption}`, loading: "lazy", title: "Click to enlarge" });
    im.addEventListener("click", () => openLightbox(src, caption));
    return el("figure", { class: "shot" }, im);
  });
  return el("div", { class: "msg agent shot-msg" }, meta, ...figs);
}

// openLightbox shows one image full size; click or Esc closes it.
function openLightbox(src, caption) {
  const close = () => {
    overlay.remove();
    document.removeEventListener("keydown", onKey, true);
  };
  const onKey = (e) => e.key === "Escape" && close();
  const overlay = el("div", { class: "lightbox", role: "dialog", "aria-label": caption, title: "Click to close" },
    el("img", { src, alt: caption }), el("div", { class: "lightbox-caption" }, caption));
  overlay.addEventListener("click", close);
  document.addEventListener("keydown", onKey, true);
  document.body.append(overlay);
}

// ---------- Markdown files (spec 116) ----------

// Tools whose arguments carry a whole file: path and content.
const WRITE_TOOLS = new Set(["Write", "write_file", "create_or_update_file"]);
const MD_NAME = /\.(md|markdown)$/i;

// markdownFile returns {name, path, text} when a tool call wrote a whole
// Markdown file, else null. Edits carry only a fragment, so they don't count.
function markdownFile(tool) {
  if (!tool || !WRITE_TOOLS.has(tool.name) || !tool.args) return null;
  let args;
  try {
    args = JSON.parse(tool.args);
  } catch {
    return null;
  }
  const p = typeof args?.file_path === "string" ? args.file_path : typeof args?.path === "string" ? args.path : "";
  if (!MD_NAME.test(p) || typeof args.content !== "string") return null;
  return { name: p.split("/").pop(), path: p, text: args.content };
}

function fileSize(text) {
  const n = new TextEncoder().encode(text).length;
  return n < 1024 ? `${n} B` : n < 1048576 ? `${(n / 1024).toFixed(1)} KB` : `${(n / 1048576).toFixed(1)} MB`;
}

// copyIcon and saveIcon are the small Copy and Download buttons of a chip
// and of the preview's header.
function copyIcon(file) {
  const b = el("button", { class: "msg-action", type: "button", title: "Copy Markdown", "aria-label": `Copy ${file.name}`, html: ICON.copy });
  b.addEventListener("click", async (e) => {
    e.stopPropagation();
    try {
      await navigator.clipboard.writeText(file.text);
      b.innerHTML = ICON.check;
      b.classList.add("done");
      setTimeout(() => { b.innerHTML = ICON.copy; b.classList.remove("done"); }, 1200);
    } catch (err) {
      toast(`Could not copy: ${err?.message || err}`, "error");
    }
  });
  return b;
}

function saveIcon(file) {
  const b = el("button", { class: "msg-action", type: "button", title: "Download", "aria-label": `Download ${file.name}`, html: ICON.download });
  b.addEventListener("click", async (e) => {
    e.stopPropagation();
    try {
      const p = await api("SaveTextFile", file.name, file.text);
      if (p) toast(`Saved ${p.split("/").pop()}`, "info");
    } catch (err) {
      toast(`Could not save ${file.name}: ${err?.message || err}`, "error");
    }
  });
  return b;
}

// fileChip is one Markdown file in the transcript: its name and size open
// the preview; Copy and Download act on the source.
function fileChip(file) {
  return el("div", { class: "file-chip" },
    el("button", { class: "file-open", type: "button", title: file.path ? `Preview ${file.path}` : "Preview", onclick: () => openPreview(file) },
      el("span", { class: "kind-icon", "aria-hidden": "true" }, "▤"),
      el("span", { class: "file-name" }, file.name),
      el("span", { class: "file-size" }, fileSize(file.text))),
    copyIcon(file), saveIcon(file));
}

// fileNode shows a file a tool wrote, outside the collapsed tool group, so
// it is visible at a glance (like shotPreview).
function fileNode(file, author, time) {
  const meta = el("div", { class: "meta" });
  meta.append(el("span", { class: "author", style: author ? `color:hsl(${hue(author)} 55% 50%)` : "" }, author || "Agent"));
  if (time) meta.append(el("span", {}, when(time)));
  return el("div", { class: "msg agent file-msg" }, meta, fileChip(file));
}

// openPreview renders a Markdown file in a sheet over the chat, the way
// replies are rendered (raw HTML escaped, Mermaid drawn). Esc or × closes.
async function openPreview(file) {
  const close = () => {
    overlay.remove();
    document.removeEventListener("keydown", onKey, true);
  };
  const onKey = (e) => {
    if (e.key === "Escape") {
      e.stopPropagation();
      close();
    }
  };
  const body = el("div", { class: "preview-body bubble" }, el("div", { class: "working" }, el("span", { class: "spinner" }), "Rendering…"));
  const source = el("pre", { class: "preview-source", hidden: true }, file.text);
  const toggle = el("button", { class: "ghost small", type: "button", title: "Show the Markdown source" }, "Source");
  toggle.addEventListener("click", () => {
    const raw = source.hidden;
    source.hidden = !raw;
    body.hidden = raw;
    toggle.textContent = raw ? "Preview" : "Source";
  });
  const sheet = el("div", { class: "preview-sheet", role: "dialog", "aria-label": file.name },
    el("div", { class: "preview-head" },
      el("span", { class: "kind-icon", "aria-hidden": "true" }, "▤"),
      el("span", { class: "preview-title" }, el("span", { class: "file-name" }, file.name), file.path && file.path !== file.name ? el("span", { class: "row-sub" }, file.path) : ""),
      copyIcon(file), saveIcon(file), toggle,
      el("button", { class: "ghost small", type: "button", title: "Close (Esc)", "aria-label": "Close", onclick: close }, "×")),
    body, source);
  const overlay = el("div", { class: "preview-overlay" }, sheet);
  overlay.addEventListener("click", (e) => e.target === overlay && close());
  document.addEventListener("keydown", onKey, true);
  document.body.append(overlay);
  try {
    body.innerHTML = await api("Markdown", file.text);
    renderMermaid(body);
  } catch (err) {
    body.replaceChildren(el("pre", { class: "preview-source" }, file.text));
    logUI(`preview failed: ${err}`);
  }
}

// toolCard shows one tool call the way kagent's chat does: the tool name, a
// one-line summary and its state; arguments and result expand on click. All
// tool text is inserted as text, never as HTML.
function toolCard(tool) {
  const card = el("details", { class: "tool", "data-call": tool.callId, title: tool.server ? `${tool.server} · ${tool.name}` : tool.name });
  card.append(el("summary", {},
    el("span", { class: "tool-icon", "aria-hidden": "true" }, "⚙"),
    el("span", { class: "tool-name" }, tool.name || "tool"),
    el("span", { class: "tool-summary" }, tool.summary || ""),
    el("span", { class: "tool-state" })));
  card.append(el("div", { class: "tool-body" },
    el("div", { class: "tool-label" }, "Arguments"), el("pre", { class: "tool-args" }),
    el("div", { class: "tool-label" }, "Result"), el("pre", { class: "tool-result" })));
  updateToolCard(card, tool);
  return card;
}

function updateToolCard(card, tool) {
  if (tool.name) card.querySelector(".tool-name").textContent = tool.name;
  if (tool.summary) card.querySelector(".tool-summary").textContent = tool.summary;
  if (tool.args) card.querySelector(".tool-args").textContent = tool.args;
  setToolState(card, tool.isError ? "error" : tool.done ? "done" : "running");
  if (tool.done) card.querySelector(".tool-result").textContent = tool.result || "(no output)";
  else card.querySelector(".tool-result").textContent = "Waiting for the result…";
}

// Tool card states: a call that never got a result before its turn ended is
// "stopped" (CopilotKit's CallStatus); one held for a person's approval is
// "waiting", then "allowed" or "denied" (spec 109).
const TOOL_STATES = { running: "running…", done: "done", error: "error", stopped: "stopped", waiting: "waiting for you", allowed: "allowed", denied: "denied" };

function setToolState(card, s) {
  card.dataset.state = s;
  card.querySelector(".tool-state").textContent = TOOL_STATES[s];
  if (s === "stopped") card.querySelector(".tool-result").textContent = "No result: the turn ended first.";
}

const toolCardFor = (callId) => callId && $("transcript").querySelector(`details.tool[data-call="${CSS.escape(callId)}"]`);

function bubble(role, content, author, time, markdown) {
  const body = role === "user" ? el("div", { class: "bubble" }, content) : el("div", { class: "bubble", html: content || "" });
  const meta = el("div", { class: "meta" });
  if (role !== "user") {
    const name = author || "Agent";
    meta.append(el("span", { class: "author", style: author ? `color:hsl(${hue(author)} 55% 50%)` : "" }, name));
  }
  if (time) meta.append(el("span", {}, when(time)));
  const node = el("div", { class: "msg " + role }, meta, body);
  if (markdown) node.dataset.md = markdown;
  node.append(messageActions(node, role));
  return node;
}

const ICON = {
  copy: '<svg viewBox="0 0 16 16" aria-hidden="true"><rect x="5" y="5" width="9" height="9" rx="2"/><path d="M11 5V3.5A1.5 1.5 0 0 0 9.5 2h-6A1.5 1.5 0 0 0 2 3.5v6A1.5 1.5 0 0 0 3.5 11H5"/></svg>',
  check: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M3 8.5l3 3 7-7"/></svg>',
  download: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M8 2.5v8"/><path d="M4.5 7.5L8 11l3.5-3.5"/><path d="M3 13.5h10"/></svg>',
  replay: '<svg viewBox="0 0 16 16" aria-hidden="true"><path d="M2.5 8a5.5 5.5 0 1 0 1.6-3.9"/><path d="M2.5 2.5v3h3"/></svg>',
};

// messageActions is the hover row under a message: Copy for every message
// (the Markdown source when known, else the shown text), and Replay for the
// user's own messages, which sends the same text again.
function messageActions(node, role) {
  const copy = el("button", { class: "msg-action", type: "button", title: "Copy", "aria-label": "Copy message", html: ICON.copy });
  copy.addEventListener("click", async () => {
    const text = node.dataset.md || node.querySelector(".bubble")?.innerText || "";
    try {
      await navigator.clipboard.writeText(text.trim());
      copy.innerHTML = ICON.check;
      copy.classList.add("done");
      setTimeout(() => { copy.innerHTML = ICON.copy; copy.classList.remove("done"); }, 1200);
    } catch (err) {
      toast(`Could not copy: ${err?.message || err}`);
    }
  });
  const row = el("div", { class: "msg-actions" }, copy);
  if (role === "user") {
    const replay = el("button", { class: "msg-action", type: "button", title: "Send again", "aria-label": "Send this message again", html: ICON.replay });
    replay.addEventListener("click", () => resend(node.querySelector(".bubble")?.textContent || ""));
    row.append(replay);
  }
  return row;
}

// resend sends text again through the composer, as Replay and Retry do.
function resend(text) {
  if (state.turn) return toast("Wait until the agent finishes its reply");
  if (state.pause) return toast("Answer the agent's request first");
  input.value = text;
  input.dispatchEvent(new Event("input"));
  $("composer").requestSubmit();
}

// ---------- chat ----------

const input = $("input");
input.addEventListener("input", () => {
  input.style.height = "auto";
  input.style.height = Math.min(input.scrollHeight, 180) + "px";
  showSend();
  renderSlash();
});
input.addEventListener("keydown", (e) => {
  if (slashKey(e)) return;
  // Never send while an input method is still composing (OpenBot's
  // lib/composing.ts); WebKit reports some of those keys only as 229.
  if (e.key === "Enter" && !e.shiftKey && !e.isComposing && e.keyCode !== 229) {
    e.preventDefault();
    $("composer").requestSubmit();
  }
});

$("composer").addEventListener("submit", (e) => {
  e.preventDefault();
  const text = input.value.trim();
  if (!text || !state.agent) return;
  if (state.pause) {
    // Only a single free-text question takes the composer as its answer.
    if (state.pause.answerWith) {
      clearInput();
      state.pause.answerWith(text);
    } else toast("Answer the agent's request above first");
    return;
  }
  if (state.turn) return queueMessage(text);
  sendText(text);
});

function clearInput() {
  input.value = "";
  input.dispatchEvent(new Event("input"));
}

// sendText sends one message. If kagent never takes it, the text goes back
// into the composer (OpenBot's NOT_SENT).
async function sendText(text) {
  const box = $("transcript");
  const mine = bubble("user", text, null, new Date().toISOString());
  box.append(mine);
  clearInput();
  const a = state.agent;
  try {
    await startTurn(api("Send", a.ref.namespace, a.ref.name, state.sessionId, text), text);
  } catch (err) {
    mine.remove();
    input.value = input.value.trim() ? `${text}\n\n${input.value}` : text;
    input.dispatchEvent(new Event("input"));
    box.append(failed(`Your message wasn't sent. Try again. (${err?.message || err})`));
    scrollToEnd(box);
  }
}

// startTurn runs one reply: a message, the queue, Replay and an answer to a
// pause all start the same way. call is the pending Send or Respond; text,
// for a message, names a new chat. It throws if the reply never started.
async function startTurn(call, text, reattach = false) {
  const box = $("transcript");
  const key = state.sessionId;
  box.querySelector(":scope > .empty, :scope > .intro")?.remove();
  const working = el("div", { class: "working" }, el("span", { class: "spinner" }), el("span", { class: "shimmer" }, "Agent working…"));
  box.append(working);
  follow.on = true;
  scrollToEnd(box);
  // Holds the composer while Send is in flight; replaced once it returns.
  const pending = { pending: true, working, sessionId: key };
  state.turns.set(key, pending);
  setBusy(true);
  const a = state.agent;
  try {
    const turn = await call;
    const t = {
      messageId: turn.messageId, sessionId: turn.sessionId, agent: a?.ref, agentName: a?.displayName, reattached: reattach,
      parts: new Map(), tools: new Map(), shots: new Set(), groups: [], group: null, working: pending.working,
      ticker: setInterval(tickTurn, 1000),
    };
    if (state.turns.get(key) === pending) state.turns.delete(key);
    state.turns.set(turn.sessionId, t);
    if (key !== turn.sessionId && state.queues.has(key)) { // a new chat got its id
      state.queues.set(turn.sessionId, state.queues.get(key));
      state.queues.delete(key);
    }
    // Only if the user is still on this new chat: they may have switched
    // agent or chat while Send was in flight.
    if (text && !state.sessionId && state.agent === a && working.isConnected) {
      state.sessionId = turn.sessionId;
      state.sessions.unshift({ id: turn.sessionId, name: title(text), updatedAt: new Date().toISOString() });
      setBusy(true); // the chat has its id now: New chat is free again
    }
    renderSessions();
    renderAgents();
    return turn;
  } catch (err) {
    pending.working.remove();
    if (state.turns.get(key) === pending) state.turns.delete(key);
    if (key === state.sessionId) setBusy(false);
    throw err;
  }
}

// tickTurn moves the clocks of the turn's open tool groups.
function tickTurn() {
  state.turn?.groups?.forEach((g) => !g.dataset.ended && updateGroup(g));
}

// turnFor finds the reply a chat event belongs to, whichever chat it runs in.
function turnFor(messageId) {
  for (const t of state.turns.values()) if (t.messageId === messageId) return t;
  return null;
}

// failed shows an error. With retry, a turn that failed after it started
// gets Retry, which sends the user's message before it again.
function failed(text, retry) {
  const m = bubble("agent", "", null, new Date().toISOString());
  m.classList.add("failed");
  m.querySelector(".bubble").textContent = text;
  if (retry) {
    const b = el("button", { class: "ghost small retry", type: "button", title: "Send your last message again" }, "Retry");
    b.addEventListener("click", () => {
      let prev = m.previousElementSibling;
      while (prev && !prev.classList.contains("user")) prev = prev.previousElementSibling;
      const text = prev?.querySelector(".bubble")?.textContent;
      if (!text) return toast("No message to send again");
      if (!state.turn && !state.pause) b.disabled = true;
      resend(text);
    });
    m.querySelector(".bubble").append(el("div", { class: "retry-row" }, b));
  }
  return m;
}

function setBusy(busy) {
  showSend();
  $("stop").hidden = !busy;
  $("new-session").disabled = busy && !state.sessionId; // only while a new chat is being created
  renderComputer(); // Checkpoint and Clone wait for the reply
  if (!$("feedback")?.querySelector("form")) renderFeedback(); // a new chat gets its id; an open comment box stays
}

// Send stays next to Stop while there is text to queue (OpenBot).
function showSend() {
  $("send").hidden = !!state.turn && !input.value.trim();
  $("send").title = state.turn ? "Send when the agent finishes" : "";
}

async function stopTurn() {
  const t = state.turn;
  if (!t || t.pending) return;
  await api("Stop", t.messageId).catch((err) => toast(String(err?.message || err)));
}
$("stop").addEventListener("click", stopTurn);

// ---------- queue (spec 110) ----------

// Messages typed while a reply streams wait as faded bubbles and go out as
// one message when the turn ends, however it ends (OpenBot's composer
// queue). An open approval or question holds them.
function queueMessage(text) {
  const node = bubble("user", text, null, null);
  node.classList.add("queued");
  node.querySelector(".msg-actions").remove();
  const item = { text, node };
  const rm = el("button", { type: "button", class: "queued-remove", title: "Remove", "aria-label": "Remove queued message" }, "✕");
  rm.addEventListener("click", () => {
    state.queue = state.queue.filter((q) => q !== item);
    node.remove();
  });
  node.append(el("div", { class: "queued-note" }, "Not sent yet", rm));
  state.queue.push(item);
  $("transcript").append(node);
  clearInput();
  scrollToEnd($("transcript"));
}

function flushQueue() {
  if (!state.queue.length || state.turn || state.pause || !state.agent) return;
  const text = state.queue.map((q) => q.text).join("\n\n");
  state.queue.forEach((q) => q.node.remove());
  state.queue = [];
  sendText(text);
}

// ---------- slash commands (spec 110) ----------

// "/" at the very start of the composer opens client-side commands (OpenBot's
// composer triggers). Anything else that starts with "/" is sent as typed.
const COMMANDS = [
  { name: "new", hint: "Start a new chat", run: () => $("new-session").click() },
  { name: "schedules", hint: "Show this agent's schedules", run: () => openPanelTab("schedules") },
  { name: "activity", hint: "Show the chat's computer and runtime", run: () => openPanelTab("activity") },
  { name: "library", hint: "Show links and files from recent chats", run: () => openPanelTab("library") },
  { name: "computer", hint: "Open the agent computer screen", when: () => state.agent?.tools?.includes("mcp-desktop"), run: () => screen.open() },
  { name: "terminal", hint: "Open a shell on the agent computer", when: () => state.agent?.tools?.includes("mcp-desktop"), run: () => screen.open("terminal") },
  { name: "chats", hint: "Show or hide the chats list", run: () => showChats($("chat-layout").classList.contains("chats-hidden")) },
];
const slash = { items: [], active: 0 };

// matchCommands is the menu for the composer text: "/" plus a prefix of a
// name, or a word of the hint.
function matchCommands(text) {
  const m = /^\/([\w-]*)$/.exec(text);
  if (!m) return [];
  const q = m[1].toLowerCase();
  return COMMANDS.filter((c) => (!c.when || c.when()) && (c.name.startsWith(q) || c.hint.toLowerCase().split(/\W+/).some((w) => q && w.startsWith(q))));
}

function openPanelTab(tab) {
  if (screen.isOpen()) screen.close();
  showPanel(true);
  showPanelTab(tab);
}

function renderSlash() {
  const menu = $("slash-menu");
  slash.items = input.disabled ? [] : matchCommands(input.value);
  slash.active = Math.min(slash.active, Math.max(0, slash.items.length - 1));
  menu.hidden = !slash.items.length;
  input.setAttribute("aria-expanded", String(!menu.hidden));
  menu.replaceChildren(...slash.items.map((c, i) => {
    const li = el("li", { id: `slash-${c.name}`, role: "option", class: i === slash.active ? "active" : "", "aria-selected": String(i === slash.active) },
      el("span", { class: "slash-name" }, `/${c.name}`), el("span", { class: "slash-hint" }, c.hint));
    li.addEventListener("mousedown", (e) => {
      e.preventDefault(); // keep focus in the composer
      runSlash(c);
    });
    return li;
  }));
  if (menu.hidden) input.removeAttribute("aria-activedescendant");
  else input.setAttribute("aria-activedescendant", `slash-${slash.items[slash.active].name}`);
}

function runSlash(c) {
  clearInput();
  c.run();
}

// slashKey handles the menu's keys; true means the key was used.
function slashKey(e) {
  if ($("slash-menu").hidden || e.isComposing) return false;
  const n = slash.items.length;
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    slash.active = (slash.active + (e.key === "ArrowDown" ? 1 : n - 1)) % n;
    renderSlash();
  } else if (e.key === "Enter" || e.key === "Tab") {
    runSlash(slash.items[slash.active]);
  } else if (e.key === "Escape") {
    $("slash-menu").hidden = true;
    input.setAttribute("aria-expanded", "false");
  } else return false;
  e.preventDefault();
  return true;
}
input.addEventListener("blur", () => ($("slash-menu").hidden = true));

// ---------- approvals and questions (spec 109) ----------

// pauseCard shows an agent waiting for a person, in the transcript where the
// paused call would have run: Allow or Deny per tool call (OpenBot's inline
// approval), or its ask_user questions. live is false for a pause left
// behind in history, which can no longer be answered.
function pauseCard(p, live) {
  const asker = p.subagent || "The agent";
  const head = el("div", { class: "pause-head" }, p.kind === "approval" ? `Needs your approval${p.subagent ? ` · asked by ${p.subagent}` : ""}` : `${asker} asks`);
  const card = el("div", { class: "pause-card", role: "group", "aria-label": head.textContent }, head);
  const node = el("div", { class: "msg agent pause-msg" + (live ? " live" : "") }, card);
  node.pauseData = p;
  if (!live) {
    card.append(el("div", { class: "pause-done" }, "Not answered"));
    return node;
  }
  if (p.hint) card.append(el("p", { class: "pause-hint" }, p.hint));
  const send = el("button", { type: "button", class: "pause-send", disabled: true }, "Send");
  send.addEventListener("click", () => submit()); // several calls or questions: nothing submits by itself
  const error = el("div", { class: "pause-error", role: "alert", hidden: true });
  const body = el("div", { class: "pause-body" });
  card.append(body, error, el("div", { class: "pause-actions" }, send));
  let collect; // the chat.Response, or null while something is undecided

  if (p.kind === "approval") {
    const picked = new Map(); // id -> true (allow) or false (deny)
    const reasons = new Map();
    for (const t of p.tools) {
      const allow = el("button", { type: "button", class: "choice", "aria-pressed": "false" }, "Allow");
      const deny = el("button", { type: "button", class: "choice deny", "aria-pressed": "false" }, "Deny");
      const reason = el("input", { type: "text", class: "pause-input", placeholder: "Reason (the agent sees this)", "aria-label": `Reason for denying ${t.name}`, hidden: true });
      reason.addEventListener("keydown", (e) => e.key === "Enter" && (e.preventDefault(), submit()));
      reasons.set(t.id, reason);
      const pick = (yes) => {
        picked.set(t.id, yes);
        allow.setAttribute("aria-pressed", String(yes));
        deny.setAttribute("aria-pressed", String(!yes));
        reason.hidden = yes;
        refresh();
        if (!yes) reason.focus();
        else if (p.tools.length === 1) submit(); // one call: Allow is the answer
      };
      allow.addEventListener("click", () => pick(true));
      deny.addEventListener("click", () => pick(false));
      body.append(el("div", { class: "pause-row" },
        el("div", { class: "pause-tool", title: t.server ? `${t.server} · ${t.name}` : t.name },
          el("span", { class: "tool-name" }, t.name), el("span", { class: "tool-summary" }, t.summary || "")),
        el("div", { class: "pause-choices" }, allow, deny),
        reason,
        t.args ? el("details", { class: "pause-args" }, el("summary", {}, "Arguments"), el("pre", {}, t.args)) : null));
      const held = toolCardFor(t.callId);
      if (held) setToolState(held, "waiting");
    }
    collect = () => picked.size < p.tools.length ? null : {
      kind: "approval",
      approvals: p.tools.map((t) => ({ id: t.id, approved: picked.get(t.id), reason: picked.get(t.id) ? "" : reasons.get(t.id).value.trim() })),
      names: Object.fromEntries(p.tools.map((t) => [t.id, t.name])),
    };
  } else {
    const free = p.questions.length === 1 && !p.questions[0].choices?.length;
    const answers = p.questions.map((q, qi) => {
      const block = el("div", { class: "pause-q" }, el("div", { class: "pause-q-text" }, q.question));
      body.append(block);
      if (free) return () => [];
      if (!q.choices?.length) {
        const field = el("input", { type: "text", class: "pause-input", "aria-label": q.question });
        field.addEventListener("input", refresh);
        field.addEventListener("keydown", (e) => e.key === "Enter" && (e.preventDefault(), submit()));
        block.append(field);
        return () => (field.value.trim() ? [field.value.trim()] : []);
      }
      const chosen = new Set();
      const row = el("div", { class: "pause-choices", role: q.multiple ? "group" : "radiogroup", "aria-label": q.question });
      for (const choice of q.choices) {
        const b = el("button", { type: "button", class: "choice", "aria-pressed": "false" }, choice);
        b.addEventListener("click", () => {
          if (!q.multiple) chosen.clear();
          chosen.has(choice) ? chosen.delete(choice) : chosen.add(choice);
          row.querySelectorAll("button").forEach((x) => x.setAttribute("aria-pressed", String(chosen.has(x.textContent))));
          refresh();
          if (!q.multiple && p.questions.length === 1) submit(); // one pick answers it
        });
        row.append(b);
      }
      block.append(row);
      return () => q.choices.filter((c) => chosen.has(c)); // in the agent's order
    });
    if (free) {
      card.querySelector(".pause-actions").hidden = true;
      body.append(el("p", { class: "pause-hint" }, "Type your answer below."));
      node.answerWith = (text) => submit({ kind: "question", requestId: p.requestId, answers: [[text]] });
    }
    collect = () => {
      const all = answers.map((f) => f());
      return all.some((a) => !a.length) ? null : { kind: "question", requestId: p.requestId, answers: all };
    };
  }

  function refresh() {
    send.disabled = !collect();
  }

  async function submit(r = collect()) {
    if (!r || node.classList.contains("sending")) return;
    node.classList.add("sending");
    card.querySelectorAll("button, input").forEach((x) => (x.disabled = true));
    error.hidden = true;
    const a = state.agent;
    try {
      state.pause = null;
      composerMode();
      await startTurn(api("Respond", a.ref.namespace, a.ref.name, state.sessionId, p.taskId, r));
    } catch (err) {
      node.classList.remove("sending");
      card.querySelectorAll("button, input").forEach((x) => (x.disabled = false));
      refresh();
      error.textContent = `Not sent: ${err?.message || err}`;
      error.hidden = false;
      state.pause = node;
      composerMode();
      if (node.answerWith && !input.value.trim()) { // the composer was the answer: give it back
        input.value = r.answers[0][0];
        input.dispatchEvent(new Event("input"));
      }
      return;
    }
    for (const ap of r.approvals || []) {
      const c = p.tools.find((t) => t.id === ap.id);
      const tc = toolCardFor(c?.callId);
      if (tc) setToolState(tc, ap.approved ? "allowed" : "denied");
    }
    node.classList.remove("live", "sending");
    card.replaceChildren(head, el("div", { class: "pause-done" }, answeredText(r)));
  }

  return node;
}

// answeredText is the folded card's line, e.g. "Allowed read_file" or
// "Allowed 2, denied 1".
function answeredText(r) {
  if (r.kind === "question") return `Answered: ${r.answers.map((a) => a.join(", ")).join("; ")}`;
  const yes = r.approvals.filter((a) => a.approved), no = r.approvals.filter((a) => !a.approved);
  if (r.approvals.length === 1) {
    const a = r.approvals[0], name = r.names[a.id];
    return a.approved ? `Allowed ${name}` : `Denied ${name}${a.reason ? `: ${a.reason}` : ""}`;
  }
  return [yes.length && `Allowed ${yes.length}`, no.length && `denied ${no.length}`].filter(Boolean).join(", ").replace(/^d/, "D");
}

// composerMode locks the composer while a pause waits, unless the composer
// is the answer (a single free-text question).
function composerMode() {
  const p = state.pause;
  input.disabled = !state.agent || (!!p && !p.answerWith);
  input.placeholder = !p ? "Message" : p.answerWith ? `Answer: ${p.querySelector(".pause-q-text")?.textContent || ""}` : "Answer the request above to continue";
}

// Live replies: Go sends the whole reply rendered again on every delta.
// Assigning innerHTML each time rebuilt every block and made text flicker,
// so patch only the nodes that changed, at most once per frame. Finished
// paragraphs, code blocks and any text selection inside them stay in place.
const pendingHTML = new Map(); // .bubble element -> latest html
let patchFrame = 0;

function patchLater(target, html) {
  pendingHTML.set(target, html);
  patchFrame ||= requestAnimationFrame(flushPatches);
}

function flushPatches() {
  patchFrame = 0;
  const box = $("transcript");
  for (const [target, html] of pendingHTML) {
    const next = document.createElement("template");
    next.innerHTML = html;
    morph(target, next.content);
    // A live thought scrolls inside its own capped box.
    if (target.closest(".thought.live")) target.scrollTop = target.scrollHeight;
  }
  pendingHTML.clear();
  if (follow.on) scrollToEnd(box);
}

// morph makes parent's children equal to next's, reusing every node that
// already matches and descending into elements of the same tag and attributes.
function morph(parent, next) {
  const want = [...next.childNodes];
  want.forEach((w, i) => {
    const have = parent.childNodes[i];
    if (!have) parent.append(w);
    else if (have.isEqualNode(w)) return;
    else if (have.nodeType === Node.TEXT_NODE && w.nodeType === Node.TEXT_NODE) have.nodeValue = w.nodeValue;
    else if (have.nodeType === Node.ELEMENT_NODE && have.nodeName === w.nodeName && sameAttrs(have, w)) morph(have, w);
    else parent.replaceChild(w, have);
  });
  while (parent.childNodes.length > want.length) parent.lastChild.remove();
}

function sameAttrs(a, b) {
  if (a.attributes.length !== b.attributes.length) return false;
  for (const { name, value } of a.attributes) if (b.getAttribute(name) !== value) return false;
  return true;
}

const nearBottom = (box) => box.scrollHeight - box.scrollTop - box.clientHeight < 80;

// Follow-scroll (OpenBot's follow-intent): only the user's own scrolling up,
// or selecting text, pauses auto-scroll; content growing never changes it.
// Scrolling back near the bottom, or sending, resumes it.
const follow = { on: true, programmatic: false, pointer: false, lastTop: 0 };

// nextFollow is the whole state machine: true means follow the bottom.
function nextFollow(on, intent) {
  if (intent === "up") return false;
  if (intent === "bottom" || intent === "send") return true;
  return on;
}

function scrollToEnd(box) {
  follow.programmatic = true;
  box.scrollTop = box.scrollHeight;
  follow.lastTop = box.scrollTop;
  requestAnimationFrame(() => (follow.programmatic = false));
}

{
  const box = $("transcript");
  box.addEventListener("wheel", (e) => e.deltaY < 0 && (follow.on = nextFollow(follow.on, "up")), { passive: true });
  box.addEventListener("keydown", (e) => ["PageUp", "Home", "ArrowUp"].includes(e.key) && (follow.on = nextFollow(follow.on, "up")));
  box.addEventListener("pointerdown", () => (follow.pointer = true));
  window.addEventListener("pointerup", () => (follow.pointer = false));
  box.addEventListener("scroll", () => {
    if (follow.programmatic) return;
    // Dragging the scroll bar up is intent; content shrinking is not.
    if (follow.pointer && box.scrollTop < follow.lastTop) follow.on = nextFollow(follow.on, "up");
    else if (nearBottom(box)) follow.on = nextFollow(follow.on, "bottom");
    follow.lastTop = box.scrollTop;
  }, { passive: true });
  document.addEventListener("selectionchange", () => {
    const sel = document.getSelection();
    if (sel && !sel.isCollapsed && box.contains(sel.anchorNode)) follow.on = nextFollow(follow.on, "up");
  });
}

Events.On("chat", (ev) => {
  const up = ev.data;
  const t = turnFor(up.messageId);
  if (!t) return;
  const box = $("transcript");
  const e = up.event || {};
  const now = new Date().toISOString();
  if (t.agent) dashboards.toolEvent(t.agent, e);
  if (!t.working.isConnected) {
    // The chat isn't open: the reply runs in the background (spec 115) and
    // is drawn when the chat is opened again; it still has to end on done.
  } else if (e.kind === "delta") {
    let node = t.parts.get(e.partId);
    if (!node) {
      node = e.thought ? thoughtNode("", e.author, now, true) : bubble("agent", "", e.author, now);
      t.parts.set(e.partId, node);
      box.insertBefore(node, t.working);
      if (!e.thought) { // reply text ends a run of tool calls; thinking doesn't
        closeGroup(t.group);
        t.group = null;
      }
    }
    if (e.thought) node.dataset.last = String(Date.now());
    if (up.markdown) node.dataset.md = up.markdown;
    patchLater(node.querySelector(".thought-body") || node.querySelector(".bubble"), up.html);
  } else if (e.kind === "tool" && e.tool) {
    // One card per call id: the call creates it, the result completes it,
    // and the final task snapshot repeats both, which only re-applies them.
    let card = t.tools.get(e.tool.callId);
    if (!card) {
      if (!t.group) {
        t.group = toolGroup(e.author, now, true);
        t.groups.push(t.group);
        box.insertBefore(t.group, t.working);
      }
      card = toolCard(e.tool);
      t.tools.set(e.tool.callId, card);
      t.group.querySelector(".tool-group-body").append(card);
    } else if (e.tool.done || card.dataset.state === "running") {
      updateToolCard(card, e.tool); // a repeated call never resets a finished card
    }
    updateGroup(card.closest(".tool-group-msg"));
    const file = markdownFile(e.tool);
    if (file && !t.shots.has("md:" + e.tool.callId)) {
      t.shots.add("md:" + e.tool.callId);
      box.insertBefore(fileNode(file, e.author, now), t.working);
      closeGroup(t.group);
      t.group = null;
    }
    if (e.tool.images?.length && !t.shots.has(e.tool.callId)) {
      t.shots.add(e.tool.callId);
      box.insertBefore(shotPreview(e.tool, e.author, now), t.working);
      closeGroup(t.group);
      t.group = null;
    }
  } else if (e.kind === "status" && e.text) {
    t.working.lastChild.textContent = e.text;
  } else if (up.detached) {
    // The app stopped following it (a server switch); it goes on in kagent.
  } else if (e.kind === "failed" || up.error) {
    box.insertBefore(failed(e.text || up.error, up.error !== "Stopped."), t.working);
  } else if (e.kind === "input-required") {
    if (e.pause) {
      state.pause = box.insertBefore(pauseCard(e.pause, true), t.working);
    } else {
      // No payload: a BYO harness without kagent's HITL extension.
      const m = box.insertBefore(bubble("agent", "", null, now), t.working);
      m.querySelector(".bubble").append(e.text || "The agent needs more input.",
        el("div", { class: "muted pause-note" }, "PiBot can't answer this: the agent sent no request to reply to."));
    }
  }
  if (up.done) endTurn(t, up);
  if (follow.on) scrollToEnd(box);
});

// endTurn closes a reply however it ended: calls still running are stopped,
// groups get their final summary, live thoughts close, and queued messages go
// out unless a pause now waits for an answer.
function endTurn(t, up = {}) {
  clearInterval(t.ticker);
  if (t.agent) dashboards.turnEnded(t.agent);
  const shown = t.working.isConnected;
  if (state.turns.get(t.sessionId) === t) state.turns.delete(t.sessionId);
  renderAgents();
  if (!shown) {
    // Ended in the background (spec 115): mark the chat and say so.
    if (!up.detached) {
      state.unread.add(t.sessionId);
      const s = state.sessions.find((x) => x.id === t.sessionId);
      const agent = state.agents.find((x) => t.agent && x.ref.name === t.agent.name && x.ref.namespace === t.agent.namespace);
      toast(`${t.agentName || "An agent"} ${up.error ? "stopped" : "finished"}${s ? ` in “${sessionName(s)}”` : ""}`, up.error ? "" : "info",
        agent && (() => selectAgent(agent, t.sessionId)));
    }
    renderSessions();
    return;
  }
  for (const card of t.tools.values()) if (card.dataset.state === "running") setToolState(card, "stopped");
  t.groups.forEach((g) => (g.dataset.ended ? updateGroup(g) : closeGroup(g)));
  for (const node of t.parts.values()) finishThought(node);
  t.working.remove();
  setBusy(false);
  if (t.reattached && !up.detached && !up.error) {
    // Drawn partly from history, partly live: reload the authoritative copy.
    openSession(t.sessionId);
    if (state.agent) loadSessions(state.sessionId, false);
    return;
  }
  composerMode();
  // Apply the final text now rather than next frame, then draw diagrams.
  if (patchFrame) {
    cancelAnimationFrame(patchFrame);
    flushPatches();
  }
  for (const node of t.parts.values()) renderMermaid(node);
  if (state.pause) state.pause.querySelector("button:not([disabled]), input")?.focus();
  else input.focus();
  if (state.agent) loadSessions(state.sessionId, false); // pick up the chat's name and time
  flushQueue();
}

// revealAgent opens an agent from outside the list (tray menu, notification,
// a schedule's run link): it switches the sidebar to the agent's group, clears
// a search that would hide it, selects it and scrolls it into view.
async function revealAgent(ref, sessionId) {
  const find = () => state.agents.find((x) => x.ref.name === ref.name && x.ref.namespace === ref.namespace);
  if (!find()) await loadAgents(); // the menu can be used before the list has loaded
  const a = find() || { ref, displayName: ref.name, ready: true, group: "" };
  showView("agents");
  if (a.group) {
    state.group = a.group;
    save("pibot.group", a.group);
  }
  $("search").value = "";
  await selectAgent(a, sessionId);
  $("agent-list").querySelector("li.active")?.scrollIntoView({ block: "nearest" });
}

// ---------- alerts ----------

// Alerts live with their agent (spec 112): a badge on its sidebar row and a
// list in its panel's Schedules tab. The tray and notifications are unchanged.
const FAILED_RUNS = new Set(["FAILED", "TIMED_OUT"]);
const sameRef = (a, b) => a.name === b.name && a.namespace === b.namespace;

// agentAlerts is the agent's alerts, unread first, newest first within each.
function agentAlerts(ref) {
  return state.alerts.filter((al) => sameRef(al.agent, ref)).sort((x, y) => (x.read - y.read) || (new Date(y.at) - new Date(x.at)));
}

async function loadAlerts() {
  state.alerts = await api("Alerts").catch(() => state.alerts);
  renderAgents();
  if (panel.agent && panel.data) renderSchedules();
}

// alertBadge is red ● when an unread run of the agent failed, else the
// unread count; clicking it opens the agent's Schedules tab.
function alertBadge(a) {
  const unread = agentAlerts(a.ref).filter((al) => !al.read);
  if (!unread.length) return null;
  const failed = unread.some((al) => FAILED_RUNS.has(al.state));
  const names = [...new Set(unread.map((al) => al.schedule))].join(", ");
  return el("button", {
    class: "agent-alert" + (failed ? " bad" : ""), type: "button",
    title: `${unread.length} new: ${names}`, "aria-label": `${unread.length} new alerts for ${a.displayName}`,
    onclick: async (e) => {
      e.stopPropagation();
      await revealAgent(a.ref);
      openPanelTab("schedules");
    },
  }, failed ? "●" : unread.length);
}

Events.On("alert", loadAlerts);
Events.On("alerts", loadAlerts);
Events.On("open-view", (ev) => showView(ev.data));
// The tray's "Alerts" opens the newest unread alert's agent at its Schedules tab.
Events.On("open-alerts", async () => {
  await loadAlerts();
  const al = state.alerts.find((x) => !x.read) || state.alerts[0];
  if (!al) return showView("agents");
  await revealAgent(al.agent);
  openPanelTab("schedules");
});
Events.On("open-agent", (ev) => revealAgent(ev.data));
Events.On("open-session", (ev) => {
  const d = ev.data || {};
  if (d.alertId) api("MarkRead", d.alertId);
  if (d.name && d.sessionId) revealAgent({ namespace: d.namespace, name: d.name }, d.sessionId);
});

// ---------- start ----------

async function start() {
  const st = await api("Status").catch((err) => ({ error: String(err) }));
  showStatus(st);
  logUI(`status: ${JSON.stringify(st)}`);
  if (!st.error) await loadAgents().then(() => logUI(`agents: ${state.agents.length}`)).catch((err) => logUI(`agents failed: ${err}`));
  if (!st.error) loadAlerts();
  // Replies Go still follows (the window was reloaded): track them so their
  // chats show as running and their end is noticed.
  for (const r of (await api("Running").catch(() => [])) || []) {
    if (turnFor(r.messageId)) continue;
    state.turns.set(r.sessionId, { messageId: r.messageId, sessionId: r.sessionId, agent: r.agent, parts: new Map(), tools: new Map(), shots: new Set(), groups: [], working: el("div"), reattached: true });
  }
  renderAgents();
}
start();
if (load("pibot.panel") === "open") showPanel(true);

$("open-settings").addEventListener("click", () => Events.Emit("open-settings"));

// ---------- profiles (spec 113) ----------

// showStatus fills the footer: the profile (or the -url/env override), the
// user, and a dot for the connection. Host, proxy and error go in the tooltip.
function showStatus(st) {
  const override = st.source === "flag" || st.source === "env";
  const name = override ? `${hostOf(st.url)} (from ${st.source === "flag" ? "-url" : "env"})` : st.profile || hostOf(st.url);
  $("conn").parentElement.parentElement.classList.toggle("error", !!st.error);
  $("conn-dot").className = "conn-dot " + (st.error ? "error" : "ok");
  $("conn").textContent = st.error ? `${name} · cannot reach kagent` : `${name} · ${st.user || "connected"}`;
  $("profile-btn").title = [hostOf(st.url) + (st.proxy ? ` via ${st.proxy}` : ""), st.error].filter(Boolean).join("\n") + "\nClick to switch the kagent server";
}

$("profile-btn").addEventListener("click", openProfileMenu);

async function openProfileMenu() {
  const btn = $("profile-btn");
  if (btn.getAttribute("aria-expanded") === "true") return closeMenu();
  closeMenu();
  let v;
  try {
    v = await api("Profiles");
  } catch (err) {
    logUI(`profiles failed: ${err}`);
    Events.Emit("open-settings");
    return;
  }
  const menu = el("div", { class: "menu profile-menu", role: "menu", "aria-label": "kagent servers" });
  if (state.turns.size) menu.append(el("div", { class: "menu-title warn" }, "Replies keep running on the old server"));
  for (const p of v.profiles) {
    const here = p.id === v.inUse;
    const via = p.proxyMode === "custom" ? ` · via ${hostOf(p.proxyUrl)}` : p.proxyMode === "ssh" ? ` · via ssh ${p.proxyUrl.replace(/^ssh:\/\//, "")}` : p.proxyMode === "none" ? " · direct" : "";
    menu.append(el("button", {
      role: "menuitemradio", "aria-checked": here ? "true" : "false", class: here ? "current" : "",
      title: p.kagentUrl + via, onclick: () => useProfile(p, here),
    }, el("span", { class: "check" }, here ? "✓" : ""), el("span", { class: "name" }, p.name), el("span", { class: "host" }, hostOf(p.kagentUrl) + via)));
  }
  menu.append(el("div", { class: "menu-sep" }), el("button", { role: "menuitem", onclick: () => { closeMenu(); Events.Emit("open-settings"); } }, "Manage profiles…"));
  menu.addEventListener("keydown", menuArrows);
  document.body.append(menu);
  // Open upward from the footer, inside the window.
  const r = btn.getBoundingClientRect();
  menu.style.left = Math.max(6, Math.min(r.left, innerWidth - menu.offsetWidth - 6)) + "px";
  menu.style.top = Math.max(6, r.top - menu.offsetHeight - 4) + "px";
  btn.setAttribute("aria-expanded", "true");
  (menu.querySelector("button.current") || menu.querySelector("button"))?.focus();
  setTimeout(() => {
    document.addEventListener("mousedown", outside, true);
    document.addEventListener("keydown", escape, true);
  });
}

function menuArrows(e) {
  if (e.key !== "ArrowDown" && e.key !== "ArrowUp") return;
  e.preventDefault();
  const items = [...e.currentTarget.querySelectorAll("button:not(:disabled)")];
  const i = items.indexOf(document.activeElement);
  items[(i + (e.key === "ArrowDown" ? 1 : items.length - 1)) % items.length]?.focus();
}

async function useProfile(p, here) {
  closeMenu();
  if (here) return; // running replies are detached by Go, not cancelled (spec 115)
  $("conn").textContent = p.proxyMode === "ssh" ? `Connecting via ssh ${p.proxyUrl.replace(/^ssh:\/\//, "")}…` : `Switching to ${p.name}…`;
  $("conn-dot").className = "conn-dot";
  // The service emits "settings" and the handler below starts over.
  await api("UseProfile", p.id).catch((err) => {
    $("conn").textContent = `Can't switch: ${err?.message || err}`;
    $("conn-dot").className = "conn-dot error";
  });
}

// A malformed URL must not stop start-up.
function hostOf(u) {
  try {
    return new URL(u).host;
  } catch {
    return u || "?";
  }
}

// The kagent server changed (a profile was picked or edited): start over against it.
Events.On("settings", async () => {
  // Go detached every reply (they go on in the old server, spec 115).
  for (const t of state.turns.values()) clearInterval(t.ticker);
  state.turns.clear();
  state.queues.clear();
  state.unread.clear();
  screen.close(); // its stream used the old URL or token
  state.agent = null;
  state.agents = [];
  state.sessions = [];
  state.sessionId = "";
  state.pause = null;
  renderAgents();
  $("chat-title").textContent = "Choose an agent";
  $("chat-sub").textContent = "";
  $("session-list").replaceChildren();
  for (const id of ["new-session", "chat-search", "input", "send", "toggle-panel"]) $(id).disabled = true;
  panel.agent = null;
  $("panel-activity").replaceChildren();
  $("library-list").replaceChildren();
  $("transcript").replaceChildren(el("div", { class: "empty" }, "Pick an agent on the left to start."));
  $("conn").textContent = "Connecting…";
  $("conn-dot").className = "conn-dot";
  await start();
  dashboards.visible($("view-dashboards").classList.contains("active")); // refetch from the new server
});
