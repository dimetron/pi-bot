// Dashboards tab (spec 112): Substrate, Tools, Cluster, Egress. Plain ES
// module like screen.js; app.js passes in the helpers it shares. Every page
// is rebuilt off-screen and morphed into place, so hover and focus survive
// a refresh. Clicks are delegated through data-* attributes for the same
// reason: a reused node keeps whatever listener it was created with.

const PAGES = ["substrate", "tools", "cluster", "egress"];
const REFRESH_MS = 10_000;

// Actor states, in legend order: [css class, label].
const ACTOR_STATES = {
  RUNNING: ["running", "running"],
  RESUMING: ["resuming", "resuming"],
  SUSPENDING: ["suspending", "suspending"],
  SUSPENDED: ["suspended", "asleep"],
  CRASHED: ["crashed", "crashed"],
  REVERTING: ["resuming", "reverting"],
  DELETING: ["suspending", "deleting"],
};

export function createDashboards({ api, el, morph, load, save, openChat, avatar, agents, current }) {
  const body = document.getElementById("dash-body");
  const tabs = document.getElementById("dash-tabs");
  const d = { page: PAGES.includes(load("pibot.dashPage")) ? load("pibot.dashPage") : "substrate", on: false, timer: 0, tick: 0, substrate: null, busy: false, sel: {} };

  tabs.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-page]");
    if (!b) return;
    d.page = b.dataset.page;
    save("pibot.dashPage", d.page);
    render();
    refresh();
  });
  // Substrate selection: an actor (highlights it and its worker) or a worker
  // (highlights it and the actors it holds). Click again or Esc clears it;
  // double-click an actor, or "Open chat", opens its chat.
  const open = (t) => openChat({ namespace: t.dataset.ns, name: t.dataset.agent }, t.dataset.session);
  body.addEventListener("click", (e) => {
    const go = e.target.closest("[data-open]");
    if (go) return open(go);
    const a = e.target.closest("[data-actor]");
    const w = a ? null : e.target.closest("[data-worker]");
    if (!a && !w) return;
    const next = a ? { actor: a.dataset.actor } : { worker: w.dataset.worker };
    d.sel = d.sel.actor === next.actor && d.sel.worker === next.worker ? {} : next;
    render();
  });
  body.addEventListener("dblclick", (e) => {
    const t = e.target.closest("[data-actor][data-session]");
    if (t) open(t);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && d.on && (d.sel.actor || d.sel.worker)) {
      d.sel = {};
      render();
    }
  });
  document.addEventListener("visibilitychange", () => schedule());

  // visible starts or stops polling: only while the tab is shown and the
  // window isn't hidden.
  function visible(on) {
    d.on = on;
    if (on) render();
    schedule();
  }

  function schedule() {
    clearInterval(d.timer);
    clearInterval(d.tick);
    if (!d.on || document.hidden) return;
    refresh();
    d.timer = setInterval(refresh, REFRESH_MS);
    d.tick = setInterval(ages, 1000);
  }

  async function refresh() {
    if (d.busy || d.page !== "substrate") return render();
    d.busy = true;
    try {
      d.substrate = await api("Substrate");
    } catch (err) {
      d.substrate = { errors: { summary: String(err?.message || err) }, actors: [], workers: [], summary: {} };
    } finally {
      d.busy = false;
    }
    render();
  }

  function render() {
    tabs.querySelectorAll("button").forEach((b) => {
      b.classList.toggle("active", b.dataset.page === d.page);
      b.setAttribute("aria-selected", String(b.dataset.page === d.page));
    });
    body.dataset.page = d.page; // page-specific layout in style.css
    const next = el("div", {});
    if (d.page === "substrate") next.append(...substratePage(d.substrate));
    else if (d.page === "tools") next.append(...toolsPage());
    else next.append(phase2(d.page));
    morph(body, next);
    ages();
    fitActors();
  }

  // fitActors sizes the actor squares so the grid fills its card: the
  // biggest square (10-30 px) at which every actor still fits. The size is a
  // variable on the page body, not the grid, because morph replaces a node
  // whose attributes changed.
  function fitActors() {
    const grid = body.querySelector(".dash-card.actors .actor-grid");
    if (!grid) return;
    const n = grid.children.length;
    const gap = 5;
    const w = grid.clientWidth, h = grid.clientHeight;
    let size = 10;
    for (let s = 30; s > 10; s--) {
      const cols = Math.max(1, Math.floor((w + gap) / (s + gap)));
      if (Math.ceil(n / cols) * (s + gap) - gap <= h) { size = s; break; }
    }
    body.style.setProperty("--actor", `${size}px`);
  }
  new ResizeObserver(() => d.on && d.page === "substrate" && fitActors()).observe(body);

  // shortPod keeps what tells pods apart: "kagent-default-669f54676b-2zr59" → "…-2zr59".
  const shortPod = (name) => (/-[a-z0-9]{5}$/.test(name) ? "…" + name.slice(name.lastIndexOf("-")) : name);

  // ages rewrites every "updated N s ago" from its data-at.
  function ages() {
    for (const n of body.querySelectorAll("[data-at]")) n.textContent = `updated ${ago(n.dataset.at)}`;
  }

  // ---------- helpers ----------

  const label = (text) => el("span", { class: "dash-label" }, text);
  const age = (iso) => el("span", { class: "dash-age", "data-at": iso || "" });
  const warn = (text) => el("p", { class: "dash-warn" }, "⚠ ", text);
  const card = (cls, head, ...children) => el("section", { class: "dash-card " + cls }, el("header", { class: "dash-head" }, ...head), ...children);

  function ago(iso) {
    if (!iso || iso.startsWith("0001")) return "—";
    const s = Math.max(0, Math.round((Date.now() - new Date(iso)) / 1000));
    if (s < 60) return `${s} s ago`;
    if (s < 3600) return `${Math.round(s / 60)} min ago`;
    if (s < 86400) return `${Math.round(s / 3600)} h ago`;
    return `${Math.round(s / 86400)} d ago`;
  }
  const since = (iso) => ago(iso).replace(" ago", "");

  function bytes(n) {
    if (!n) return "0";
    const u = ["B", "KiB", "MiB", "GiB", "TiB"];
    const i = Math.min(u.length - 1, Math.floor(Math.log2(n) / 10));
    return `${(n / 2 ** (10 * i)).toFixed(i > 2 ? 1 : 0)} ${u[i]}`;
  }

  function bar(used, total, text, of = "") {
    const pct = total ? Math.min(100, Math.round((used / total) * 100)) : 0;
    return el("div", { class: "dash-bar", title: `${text} ${of} (${pct}%)`.replace("  ", " ") },
      el("span", { class: "dash-bar-fill" + (pct >= 90 ? " bad" : pct >= 70 ? " warn" : ""), style: `width:${pct}%` }),
      el("span", { class: "dash-bar-text mono" }, text));
  }

  // ---------- Substrate ----------

  function substratePage(v) {
    if (!v) return [el("div", { class: "working" }, el("span", { class: "spinner" }), "Loading Substrate…")];
    const errs = v.errors || {};
    const actors = v.actors || [];
    d.focus = focusOf(actors);
    const s = v.summary || {};
    const states = s.states || {};
    const n = (k) => states[k] || 0;
    const counts = [
      `${s.actors ?? actors.length} actors`,
      `${n("RUNNING")} running`,
      n("RESUMING") ? `${n("RESUMING")} resuming` : null,
      `${n("SUSPENDED")} asleep`,
      n("CRASHED") ? `${n("CRASHED")} crashed` : null,
    ].filter(Boolean).join(" · ");

    const more = (s.actors || 0) - actors.length;

    const actorCard = card("wide actors", [label("ACTORS"), el("span", { class: "dash-counts mono" }, counts), age(v.updatedAt)],
      errs.actors ? warn(`Actors: ${errs.actors}`) : null,
      errs.summary ? warn(`Summary: ${errs.summary}`) : null,
      el("div", { class: "actor-grid", role: "list" }, ...actors.map(actorSquare), more > 0 ? el("span", { class: "actor-more mono" }, `+${more} more`) : null),
      routerLine(actors),
      el("div", { class: "legend" }, ...["RUNNING", "RESUMING", "SUSPENDING", "SUSPENDED", "CRASHED"].map((k) =>
        el("span", { class: "legend-item" }, el("span", { class: "actor s-" + ACTOR_STATES[k][0], "aria-hidden": "true" }), ACTOR_STATES[k][1]))));

    return [actorCard, workersCard(v, actors), templatesCard(actors)];
  }

  function actorSquare(a) {
    const [cls, word] = ACTOR_STATES[a.state] || ["suspended", (a.state || "unknown").toLowerCase()];
    const who = a.agent ? a.agent.name : a.template || "sandbox";
    const tip = [
      `${who}${a.title ? " · " + a.title : ""}`,
      `${a.name} · ${word}`,
      a.worker ? `on ${a.worker}` : null,
      a.crash ? `crash: ${a.crash}` : null,
      `age ${since(a.createdAt)}`,
    ].filter(Boolean).join("\n");
    const link = a.agent && a.sessionId;
    const sel = d.sel.actor === a.name || (d.sel.worker && a.worker === d.sel.worker);
    const focus = d.focus ? (mine(a) ? " mine" : " dim") : "";
    return el("button", {
      class: "actor s-" + cls + (a.sessionId ? "" : " sandbox") + (sel ? " selected" : "") + focus,
      role: "listitem", type: "button", title: tip + (link ? "\nDouble-click to open the chat" : ""), "aria-label": tip.replaceAll("\n", ", "),
      "aria-pressed": String(d.sel.actor === a.name), "data-actor": a.name,
      ...chatData(a),
    });
  }

  // mine: the actor belongs to the agent selected in the sidebar. d.focus is
  // that agent's "ns/name" while it has actors on the page, else "".
  const mine = (a) => !!a.agent && `${a.agent.namespace}/${a.agent.name}` === d.focus;
  function focusOf(actors) {
    const cur = current();
    const key = cur ? `${cur.ref.namespace}/${cur.ref.name}` : "";
    return key && actors.some((a) => a.agent && `${a.agent.namespace}/${a.agent.name}` === key) ? key : "";
  }

  // chatData is the data-* that opens an actor's chat, or nothing.
  function chatData(a) {
    if (!a.agent || !a.sessionId) return {};
    return { "data-session": a.sessionId, "data-agent": a.agent.name, "data-ns": a.agent.namespace };
  }

  // routerLine is the selected actor and the worker it runs on, else the
  // assigned actor that changed most recently (the API gives assignments,
  // not routing events; spec 112 §3.2).
  function routerLine(actors) {
    const head = [el("span", { class: "router-glyph" }, "⇄"), " atenet router "];
    const picked = d.sel.actor && actors.find((a) => a.name === d.sel.actor);
    if (picked) {
      const who = picked.agent ? picked.agent.name : picked.template || "sandbox";
      return el("div", { class: "router-line mono selected" }, ...head,
        el("span", { class: "router-actor" }, `actor/${picked.name}`), " → ",
        picked.worker ? el("span", { class: "router-worker" }, shortPod(picked.worker)) : el("span", { class: "muted" }, `no worker (${(ACTOR_STATES[picked.state] || [, picked.state])[1]})`),
        el("span", { class: "router-who" }, ` · ${who}${picked.title ? " · " + picked.title : ""}`),
        picked.crash ? el("span", { class: "router-crash" }, ` · ${picked.crash}`) : null,
        chatData(picked)["data-session"] ? el("button", { class: "small router-open", type: "button", "data-open": true, ...chatData(picked) }, "Open chat") : null);
    }
    if (d.focus) {
      const ours = actors.filter(mine);
      const running = ours.filter((a) => a.worker);
      const pods = [...new Set(running.map((a) => shortPod(a.worker)))];
      const n = (k) => ours.filter((a) => a.state === k).length;
      return el("div", { class: "router-line mono focus" }, ...head,
        el("span", { class: "router-actor" }, current().displayName),
        ` · ${ours.length} actor${ours.length === 1 ? "" : "s"}`,
        running.length ? [" · ", el("span", { class: "router-worker" }, `${running.length} on ${pods.join(", ")}`)] : " · none running",
        n("CRASHED") ? el("span", { class: "router-crash" }, ` · ${n("CRASHED")} crashed`) : null,
        el("span", { class: "router-hint muted" }, " · click an actor to trace it"));
    }
    const routed = actors.filter((a) => a.worker).sort((x, y) => new Date(y.updatedAt) - new Date(x.updatedAt))[0];
    return el("div", { class: "router-line mono" }, ...head,
      routed ? [el("span", { class: "router-actor" }, `actor/${routed.name}`), " → ", el("span", { class: "router-worker" }, shortPod(routed.worker))] : el("span", { class: "muted" }, "no actor assigned"),
      el("span", { class: "router-hint muted" }, " · click an actor to trace it"));
  }

  // workersCard: one card per warm worker pod, with the actors it holds and
  // what they have allocated. Every worker reports the node as its capacity
  // (live, 2026-11-16), so the bar reads "of node".
  function workersCard(v, actors) {
    // Busy pods first: they are the ones worth a look.
    const ws = [...(v.workers || [])].sort((x, y) => (y.allocated?.actors > 0) - (x.allocated?.actors > 0));
    const busy = ws.filter((w) => w.allocated?.actors > 0).length;
    const held = new Map();
    for (const a of actors) if (a.worker) held.set(a.worker, [...(held.get(a.worker) || []), a]);
    return card("workers", [label("WARM WORKER PODS"), el("span", { class: "dash-counts mono" }, `${ws.length} pods · ${busy} busy`), age(v.updatedAt)],
      v.errors?.workers ? warn(`Workers: ${v.errors.workers}`) : null,
      el("div", { class: "worker-list" }, ...ws.map((w) => {
        const on = held.get(w.pod) || [];
        const idle = !(w.allocated?.actors > 0);
        const actor = on[0];
        const picked = d.sel.actor && actors.find((a) => a.name === d.sel.actor);
        const sel = d.sel.worker === w.pod || (picked && picked.worker === w.pod);
        const ours = d.focus && on.some(mine);
        return el("button", { class: "worker" + (idle ? " idle" : "") + (sel ? " selected" : "") + (ours ? " mine" : ""), type: "button", "data-worker": w.pod, "aria-pressed": String(d.sel.worker === w.pod), title: "Click to highlight its actors" },
          el("div", { class: "worker-top" },
            el("span", { class: "worker-dot " + (w.state === "ACTIVE" ? (idle ? "idle" : "busy") : "bad") }),
            el("span", { class: "worker-name mono", title: `${w.pod} · pool ${w.pool} · ${w.state.toLowerCase()}` }, shortPod(w.pod || w.name))),
          el("div", { class: "worker-actor mono" + (idle ? " muted" : "") },
            idle ? "idle" : actor ? `actor/${actor.agent?.name || actor.name}${on.length > 1 ? ` +${on.length - 1}` : ""}` : `${w.allocated.actors} actor${w.allocated.actors > 1 ? "s" : ""}`),
          idle ? null : el("div", { class: "worker-sub muted" }, "running in sandbox"),
          idle ? null : bar(w.allocated?.cpuMillis || 0, w.capacity?.cpuMillis || 0, `${(w.allocated?.cpuMillis || 0) / 1000}/${(w.capacity?.cpuMillis || 0) / 1000} CPU`, "of the node"),
          idle ? null : bar(w.allocated?.memoryBytes || 0, w.capacity?.memoryBytes || 0, `${bytes(w.allocated?.memoryBytes)}/${bytes(w.capacity?.memoryBytes)}`, "of the node"));
      })));
  }

  // templatesCard counts actors per agent (or template for sandboxes),
  // heaviest first, with their states as a stacked strip.
  function templatesCard(actors) {
    const keyOf = (a) => (a.agent ? a.agent.name : (a.template || "?").replace(/-[0-9a-f]{12}$/, ""));
    const picked = d.sel.actor && actors.find((a) => a.name === d.sel.actor);
    const selKey = picked ? keyOf(picked) : "";
    const by = new Map();
    for (const a of actors) {
      const k = keyOf(a);
      if (!by.has(k)) by.set(k, { name: k, agent: !!a.agent, states: {} });
      const t = by.get(k);
      t.states[a.state] = (t.states[a.state] || 0) + 1;
    }
    const rows = [...by.values()].map((t) => ({ ...t, total: Object.values(t.states).reduce((x, y) => x + y, 0) })).sort((x, y) => y.total - x.total);
    return card("templates", [label("TEMPLATES"), el("span", { class: "dash-counts mono" }, `${rows.length} in use`)],
      el("div", { class: "template-list" }, ...rows.map((t) => el("div", { class: "template-row" + (t.agent ? "" : " gone") + (t.name === selKey ? " selected" : "") + (d.focus && t.agent && d.focus.endsWith("/" + t.name) ? " mine" : ""), title: t.agent ? "" : "No agent with this name now (deleted or a test agent)" },
        el("span", { class: "template-name mono" }, t.name),
        el("span", { class: "template-strip" }, ...["RUNNING", "RESUMING", "SUSPENDING", "SUSPENDED", "CRASHED"].filter((k) => t.states[k]).map((k) =>
          el("span", { class: "strip s-" + ACTOR_STATES[k][0], style: `flex:${t.states[k]}`, title: `${t.states[k]} ${ACTOR_STATES[k][1]}` }))),
        el("span", { class: "template-count mono" }, t.total)))));
  }

  // ---------- phase 2 ----------

  function phase2(page) {
    const what = page === "cluster"
      ? "Namespaces, pods and their CPU and memory from Prometheus."
      : "Hosts each sandbox reached or was refused at the egress gateway, and traffic into actors.";
    return card("wide phase2", [label(page.toUpperCase())],
      el("p", {}, what),
      el("p", { class: "muted" }, "This page needs pibot-observer, a small read-only service in the cluster (spec 112, phase 2). It isn't deployed yet."));
  }

  // ---------- Tools ----------

  // Live activity of the agent whose chat is streaming: which ring nodes have
  // a call in flight, which just failed, and who is speaking. Tool events
  // reach the UI only for the open chat, so only that agent animates.
  const live = { key: "", running: new Map(), failed: new Map(), author: "", now: "" };
  const keyOf = (ref) => (ref ? `${ref.namespace}/${ref.name}` : "");

  // A server's icon: a whole word of its name names a vendored mark.
  const ICON_WORDS = {
    github: "github", linear: "linear", huggingface: "huggingface", hf: "huggingface", x: "x", twitter: "x",
    gmail: "gmail", calendar: "googlecalendar", drive: "googledrive", youtube: "youtube", tubealfred: "youtube",
    notion: "notion", figma: "figma", grafana: "grafana", stripe: "stripe", atlassian: "atlassian", jira: "atlassian",
    kubernetes: "kubernetes", k8s: "kubernetes", tool: "kubernetes", desktop: "googlechrome", browser: "googlechrome",
  };
  function serverIcon(name) {
    for (const w of name.toLowerCase().split(/[^a-z0-9]+/)) if (ICON_WORDS[w]) return ICON_WORDS[w];
    return "";
  }

  // nodeOf finds the ring node a tool call belongs to: the MCP server the
  // harness names (mcp__<server>__<tool>), a sub-agent called as a tool, or
  // a server whose name the tool name contains. "" means "somewhere else".
  function nodeOf(a, tool) {
    const servers = a.tools || [];
    const subs = a.subagents || [];
    if (tool.server) {
      const s = servers.find((x) => x === tool.server || x.startsWith(tool.server) || tool.server.startsWith(x));
      if (s) return s;
    }
    if (subs.includes(tool.name)) return tool.name;
    return servers.find((x) => tool.name.toLowerCase().includes(x.split("-")[0])) || "";
  }

  function toolEvent(ref, e) {
    const a = agents().find((x) => keyOf(x.ref) === keyOf(ref));
    if (!a) return;
    if (live.key !== keyOf(ref)) Object.assign(live, { key: keyOf(ref), running: new Map(), failed: new Map(), author: "", now: "" });
    if (e.author && (a.subagents || []).includes(e.author)) live.author = e.author;
    if (e.kind === "tool" && e.tool) {
      const node = nodeOf(a, e.tool);
      const id = e.tool.callId;
      if (!e.tool.done) {
        live.running.set(id, node);
        live.now = `${e.tool.name}${e.tool.summary ? " " + e.tool.summary : ""}`;
      } else {
        live.running.delete(id);
        if (e.tool.isError) live.failed.set(node, Date.now());
      }
    }
    if (d.on && d.page === "tools") render();
  }

  function turnEnded(ref) {
    if (live.key !== keyOf(ref)) return;
    live.running.clear();
    live.author = "";
    live.now = "";
    if (d.on && d.page === "tools") render();
  }

  // The Tools page shows the agent selected in the sidebar.
  function agentChanged() {
    if (d.on && (d.page === "tools" || d.page === "substrate")) render();
  }

  function toolsPage() {
    const a = current();
    if (!a) return [el("div", { class: "empty" }, "Pick an agent in the sidebar to see its tools.")];
    const cards = [hubCard(a)];
    if (a.subagents?.length) cards.push(teamCard(a));
    return cards;
  }

  // hubCard: the agent in the middle, its MCP servers and sub-agents around
  // it on an ellipse. Links are an SVG in a 0-100 box stretched over the
  // card; tiles and dots are HTML placed by percent, so neither distorts.
  function hubCard(a) {
    const isLive = live.key === keyOf(a.ref);
    const servers = a.tools || [];
    const subs = a.subagents || [];
    const nodes = [...servers.map((name) => ({ name, kind: "mcp" })), ...subs.map((name) => ({ name, kind: "agent" }))];
    const busy = new Set(isLive ? live.running.values() : []);
    const now = Date.now();
    const failed = (name) => isLive && now - (live.failed.get(name) || 0) < 4000;
    const pos = nodes.map((_, i) => {
      const t = -Math.PI / 2 + (2 * Math.PI * i) / Math.max(1, nodes.length);
      return { x: 50 + 38 * Math.cos(t), y: 50 + 38 * Math.sin(t) };
    });

    // el makes HTML elements, so the SVG is built as markup.
    const svg =`<svg class="hub-links" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">${nodes.map((n, i) => {
      const p = pos[i];
      const mx = (50 + p.x) / 2 + (p.y - 50) * 0.12, my = (50 + p.y) / 2 - (p.x - 50) * 0.12;
      const cls = busy.has(n.name) ? " busy" : failed(n.name) ? " bad" : "";
      return `<path class="hub-link${cls}" d="M50 50 Q${mx.toFixed(2)} ${my.toFixed(2)} ${p.x.toFixed(2)} ${p.y.toFixed(2)}" vector-effect="non-scaling-stroke"/>`;
    }).join("")}</svg>`;

    const tiles = nodes.map((n, i) => {
      const p = pos[i];
      const icon = n.kind === "mcp" ? serverIcon(n.name) : "";
      const state = busy.has(n.name) ? " busy" : failed(n.name) ? " bad" : isLive && live.author === n.name ? " speaking" : "";
      return el("div", { class: `hub-node ${n.kind}${state}`, style: `left:${p.x}%;top:${p.y}%`, title: n.kind === "mcp" ? `RemoteMCPServer ${n.name}` : `Sub-agent ${n.name}` },
        el("span", { class: "hub-tile" }, icon
          ? el("img", { src: `/icons/mcp/${icon}.svg`, alt: "", draggable: "false" })
          : el("span", { class: "hub-letter", style: `--h:${hueOf(n.name)}` }, n.name[0].toUpperCase())),
        el("span", { class: "hub-name mono" }, n.name));
    });
    // One dot per call in flight, travelling centre → node and back.
    const dots = [...(isLive ? live.running.values() : [])].map((name) => {
      const i = nodes.findIndex((n) => n.name === name);
      return i < 0 ? null : el("span", { class: "hub-dot", style: `--x:${pos[i].x}%;--y:${pos[i].y}%` });
    });
    const center = el("div", { class: "hub-center" + (isLive && live.running.size ? " busy" : "") }, avatar(a.displayName, a.ready, a.icon, a.mascot), el("span", { class: "hub-name" }, a.displayName));
    const stage = el("div", { class: "hub", html: svg });
    stage.append(...tiles, ...dots, center);

    return card("wide hub-card", [label("TOOLS"), el("span", { class: "dash-agent" }, a.displayName), el("span", { class: "dash-counts mono" }, `${servers.length} MCP server${servers.length === 1 ? "" : "s"} · ${subs.length} sub-agent${subs.length === 1 ? "" : "s"}`)],
      nodes.length ? stage : el("p", { class: "muted" }, `${a.displayName} has no MCP tools or sub-agents.`),
      el("div", { class: "hub-now mono" + (isLive && live.now ? "" : " muted") },
        isLive && live.running.size ? [el("span", { class: "router-glyph" }, "⟳"), " ", live.now] : isLive ? "idle" : "Open a chat with this agent to watch its tool calls live."));
  }

  // teamCard: the orchestrator on top, its sub-agents below on curved links;
  // the one speaking (kagent.dev/a2a/author) is lit.
  function teamCard(a) {
    const isLive = live.key === keyOf(a.ref);
    const subs = a.subagents;
    const xs = subs.map((_, i) => ((i + 1) * 100) / (subs.length + 1));
    const svg = `<svg class="team-links" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">${xs.map((x, i) =>
      `<path class="hub-link${isLive && live.author === subs[i] ? " busy" : ""}" d="M50 22 C50 50 ${x.toFixed(2)} 45 ${x.toFixed(2)} 72" vector-effect="non-scaling-stroke"/>`).join("")}</svg>`;
    const stage = el("div", { class: "team", html: svg });
    stage.append(
      el("div", { class: "team-lead" }, avatar(a.displayName, a.ready, a.icon, a.mascot), el("span", {}, a.displayName)),
      ...subs.map((s, i) => el("div", { class: "team-member" + (isLive && live.author === s ? " speaking" : ""), style: `left:${xs[i]}%` },
        el("span", { class: "hub-letter round", style: `--h:${hueOf(s)}` }, s[0].toUpperCase()), el("span", { class: "hub-name mono" }, s))));
    return card("wide team-card", [label("TEAM"), el("span", { class: "dash-counts mono" }, `orchestrator + ${subs.length}`)],
      stage,
      el("div", { class: "hub-now" + (isLive && live.author ? "" : " muted") }, isLive && live.author ? `Looping in ${live.author}…` : "No sub-agent active."));
  }

  function hueOf(name) {
    let h = 0;
    for (const ch of name) h = (h * 31 + ch.codePointAt(0)) >>> 0;
    return h % 360;
  }

  return { visible, agentChanged, toolEvent, turnEnded };
}
