// Settings window: kagent profiles (spec 113), the agent computer, sign-ins
// and Langfuse. Test connects without switching; Use switches the running app
// (desktop.Service).
import { Call, Events } from "/wails/runtime.js";
import { applyTheme, themePref } from "/theme.js";

const SVC = "github.com/dimetron/pi-bot/internal/desktop.Service.";
const api = (method, ...args) => Call.ByName(SVC + method, ...args);
const $ = (id) => document.getElementById(id);

if (!navigator.userAgent.includes("Mac OS X")) document.documentElement.classList.add("non-mac");

// ---------- appearance (spec 117) ----------

function showTheme(p) {
  for (const b of document.querySelectorAll("#theme-choice button")) {
    const on = b.dataset.themeValue === p;
    b.classList.toggle("active", on);
    b.setAttribute("aria-checked", String(on));
  }
}

for (const b of document.querySelectorAll("#theme-choice button")) {
  b.addEventListener("click", async () => {
    const before = themePref();
    showTheme(b.dataset.themeValue);
    applyTheme(b.dataset.themeValue);
    try {
      await api("SetTheme", b.dataset.themeValue);
    } catch (err) {
      showTheme(before);
      applyTheme(before);
      console.error("theme not saved", err);
    }
  });
}
Events.On("theme", (e) => showTheme(e.data));
api("Theme").then(showTheme).catch(() => showTheme("system"));

const SOURCES = {
  flag: "In use now: the -url flag. Picking a profile switches to it; without -url it is used at the next launch too.",
  env: "In use now: PIBOT_KAGENT_URL. Picking a profile switches to it; without that variable it is used at the next launch too.",
};

// show fills the agent computer and Langfuse forms from a saved view. After a
// save only the form that was saved is refilled (form = "computer" or
// "langfuse"), so an unsaved edit in another one survives.
function show(view, form) {
  if (!form || form === "computer") {
    $("computer-url").value = view.agentComputerUrl || "";
    $("computer-token").value = "";
    $("computer-token").placeholder = view.agentComputerTokenSet ? "saved (leave empty to keep)" : "paste the token";
  }
  if (!form || form === "langfuse") {
    $("langfuse-host").value = view.langfuseHost || "";
    $("langfuse-public").value = view.langfusePublicKey || "";
    $("langfuse-secret").value = "";
    $("langfuse-secret").placeholder = view.langfuseKeySet ? "saved (leave empty to keep)" : "sk-lf-…";
  }
  $("settings-path").textContent = view.path || "(not available)";
}

function hostOf(u) {
  try {
    return new URL(u).host;
  } catch {
    return u || "?";
  }
}

function result(text, kind) {
  const r = $("result");
  r.textContent = text;
  r.className = "result " + (kind || "");
}

function busy(on) {
  for (const id of ["test", "save", "cancel-edit"]) $(id).disabled = on;
  for (const b of $("profile-list").querySelectorAll("button")) b.disabled = on;
}

async function run(label, fn) {
  busy(true);
  result(label, "pending");
  try {
    await fn();
  } catch (err) {
    result(String(err?.message || err), "error");
  } finally {
    busy(false);
  }
}

// ---------- profiles (spec 113) ----------

const el = (tag, attrs = {}, ...kids) => {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k.startsWith("on")) n.addEventListener(k.slice(2), v);
    else if (k === "class") n.className = v;
    else n.setAttribute(k, v);
  }
  n.append(...kids);
  return n;
};

let profiles = { profiles: [] };
let editing = null; // the profile in the form, null when adding
let confirmRemove = ""; // id whose Remove was clicked once

function proxyText(p) {
  if (p.proxyMode === "custom") return `via ${p.proxyUrl}`;
  if (p.proxyMode === "ssh") return `via ssh ${p.proxyUrl.replace(/^ssh:\/\//, "")}`;
  return p.proxyMode === "none" ? "direct" : "system proxy";
}

function renderProfiles(v) {
  profiles = v;
  $("source-note").textContent = SOURCES[v.source] || "";
  const list = $("profile-list");
  list.replaceChildren(...v.profiles.map((p) => {
    const inUse = p.id === v.inUse;
    const actions = [];
    if (inUse) actions.push(el("span", { class: "badge-inuse" }, "● in use"));
    else actions.push(el("button", { type: "button", class: "ghost", onclick: () => use(p) }, "Use"));
    actions.push(el("button", { type: "button", class: "ghost", onclick: () => edit(p) }, "Edit"));
    if (!p.builtIn) {
      const armed = confirmRemove === p.id;
      actions.push(el("button", { type: "button", class: "ghost" + (armed ? " danger" : ""), onclick: () => remove(p) }, armed ? "Really remove?" : "Remove"));
    }
    return el("li", {},
      el("span", { class: "profile-who" }, el("strong", {}, p.name), el("span", { class: "muted" }, `${p.kagentUrl} · ${proxyText(p)}`)),
      ...actions);
  }));
}

async function loadProfiles() {
  renderProfiles(await api("Profiles"));
}

function input() {
  return {
    id: editing?.id || "",
    name: $("profile-name").value,
    kagentUrl: $("kagent-url").value,
    proxyMode: $("proxy-mode").value,
    proxyUrl: ["custom", "ssh"].includes($("proxy-mode").value) ? $("proxy-url").value : "",
  };
}

function proxyFields() {
  const mode = $("proxy-mode").value;
  const custom = mode === "custom";
  $("proxy-url").hidden = !custom && mode !== "ssh";
  $("proxy-hint").hidden = !custom;
  $("proxy-ssh-hint").hidden = mode !== "ssh";
  $("proxy-url").placeholder = mode === "ssh" ? "k3s" : "socks5://127.0.0.1:1080";
  $("proxy-url").setAttribute("aria-label", mode === "ssh" ? "SSH host" : "Proxy URL");
  // Switching between Custom and SSH: don't carry a URL into the other mode.
  if (proxyFields.mode && proxyFields.mode !== mode) $("proxy-url").value = editing?.proxyMode === mode ? editing.proxyUrl.replace(/^ssh:\/\//, "") : "";
  proxyFields.mode = mode;
  $("proxy-warn").hidden = !(custom && /^http:\/\//i.test($("kagent-url").value.trim()));
  $("proxy-pw-note").textContent = editing?.proxyPasswordSet ? "A password is saved; leave it out of the URL to keep it." : "";
}
$("proxy-mode").addEventListener("change", proxyFields);
$("kagent-url").addEventListener("input", proxyFields);

function edit(p) {
  editing = p;
  $("profile-form-title").textContent = p ? `Edit ${p.name}` : "Add a profile";
  $("profile-name").value = p?.name || "";
  $("kagent-url").value = p?.kagentUrl || "";
  $("profile-name").disabled = $("kagent-url").disabled = !!p?.builtIn; // Default: only the proxy changes
  $("proxy-mode").value = p?.proxyMode || "none";
  $("proxy-url").value = (p?.proxyUrl || "").replace(/^ssh:\/\//, "");
  proxyFields.mode = $("proxy-mode").value;
  $("save").textContent = p ? "Save" : "Add";
  $("cancel-edit").hidden = !p;
  result(p?.builtIn ? "The built-in Default keeps its address; only its proxy can change." : "", "");
  proxyFields();
  if (p) $(p.builtIn ? "proxy-mode" : "profile-name").focus();
}
$("cancel-edit").addEventListener("click", () => edit(null));

function use(p) {
  run(`Switching to ${p.name}…`, async () => {
    renderProfiles(await api("UseProfile", p.id));
    const st = await api("Status");
    result(st.error ? `Switched to ${p.name}, but kagent is not reachable: ${st.error}` : `Switched to ${p.name}. Connected as ${st.user}.`, st.error ? "warn" : "ok");
  });
}

function remove(p) {
  if (confirmRemove !== p.id) {
    confirmRemove = p.id;
    renderProfiles(profiles);
    return;
  }
  confirmRemove = "";
  run(`Removing ${p.name}…`, async () => {
    renderProfiles(await api("RemoveProfile", p.id));
    if (editing?.id === p.id) edit(null);
    result(`Removed ${p.name}.`, "ok");
  });
}

$("test").addEventListener("click", () => run("Connecting…", async () => {
  const st = await api("TestProfile", input());
  if (st.error) result(`Cannot reach kagent: ${st.error}`, "error");
  else result(`Connected to ${hostOf(st.url)}${st.proxy ? ` via ${st.proxy}` : ""} as ${st.user || "unknown user"}.`, "ok");
}));

$("settings-form").addEventListener("submit", (e) => {
  e.preventDefault();
  run("Saving…", async () => {
    const before = new Set(profiles.profiles.map((p) => p.id));
    const v = await api("SaveProfile", input()); // rejects a bad name, URL or proxy
    renderProfiles(v);
    const saved = editing ? v.profiles.find((p) => p.id === editing.id) : v.profiles.find((p) => !before.has(p.id));
    const st = await api("TestProfile", { ...input(), id: saved?.id || "" });
    edit(null);
    const what = saved ? `Saved ${saved.name}.` : "Saved.";
    result(st.error ? `${what} kagent is not reachable: ${st.error}` : `${what} Connected as ${st.user}.`, st.error ? "warn" : "ok");
  });
});

// The main window switched profiles: show which one is in use.
Events.On("settings", () => loadProfiles().catch(() => {}));

api("Settings").then((v) => show(v)).catch((err) => result(String(err?.message || err), "error"));
loadProfiles().catch((err) => result(String(err?.message || err), "error"));
edit(null);

function computerResult(text, kind) {
  const r = $("computer-result");
  r.textContent = text;
  r.className = "result " + (kind || "");
}

$("computer-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    show(await api("SaveAgentComputer", $("computer-url").value, $("computer-token").value), "computer");
    computerResult("Saved.", "ok");
  } catch (err) {
    computerResult(String(err?.message || err), "error");
  }
});

$("computer-open").addEventListener("click", async () => {
  try {
    if (!(await api("Settings")).agentComputerTokenSet) throw new Error("no agent computer token yet: add it above");
    Events.Emit("open-agent-computer");
    computerResult("Opened the agent computer window.", "ok");
  } catch (err) {
    computerResult(String(err?.message || err), "error");
  }
});

// Langfuse (spec 105): the keys for chat ratings. The secret goes to Go and
// is never read back.
function langfuseResult(text, kind) {
  const r = $("langfuse-result");
  r.textContent = text;
  r.className = "result " + (kind || "");
}

const langfuseFields = () => [$("langfuse-host").value, $("langfuse-public").value, $("langfuse-secret").value];

$("langfuse-test").addEventListener("click", async () => {
  langfuseResult("Connecting…", "pending");
  try {
    const project = await api("TestLangfuse", ...langfuseFields());
    langfuseResult(`Connected to project ${project}.`, "ok");
  } catch (err) {
    langfuseResult(String(err?.message || err), "error");
  }
});

$("langfuse-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  try {
    show(await api("SaveLangfuse", ...langfuseFields(), false), "langfuse");
    langfuseResult("Saved.", "ok");
  } catch (err) {
    langfuseResult(String(err?.message || err), "error");
  }
});

$("langfuse-clear").addEventListener("click", async () => {
  try {
    show(await api("SaveLangfuse", $("langfuse-host").value, "", "", true), "langfuse");
    langfuseResult("Keys removed. Chats can't be reported until new ones are saved.", "ok");
  } catch (err) {
    langfuseResult(String(err?.message || err), "error");
  }
});

// Sign-ins (spec 108): pick a Chrome profile and the sites whose cookies the
// agent computer gets. Go reads, decrypts and posts the cookies; this page
// only ever sees site names and counts.
const signins = { sites: [], ticked: new Set() };

function signinsResult(text, kind) {
  const r = $("signins-result");
  r.textContent = text;
  r.className = "result " + (kind || "");
}

function signinsBusy(on) {
  for (const id of ["signins-profile", "signins-save", "signins-sync", "signins-remove", "signins-auto"]) $(id).disabled = on;
}

function renderSites() {
  const q = $("signins-filter").value.trim().toLowerCase();
  const list = $("signins-sites");
  const rows = signins.sites.filter((s) => !q || s.site.includes(q) || signins.ticked.has(s.site)).slice(0, 300);
  list.replaceChildren(...rows.map((s) => {
    const box = document.createElement("input");
    box.type = "checkbox";
    box.checked = signins.ticked.has(s.site);
    box.addEventListener("change", () => {
      if (box.checked) signins.ticked.add(s.site);
      else signins.ticked.delete(s.site);
    });
    const name = document.createElement("span");
    name.className = "site";
    name.textContent = s.site;
    const count = document.createElement("span");
    count.className = "muted count";
    count.textContent = s.cookies === 1 ? "1 cookie" : `${s.cookies} cookies`;
    const label = document.createElement("label");
    label.append(box, name, count);
    const li = document.createElement("li");
    li.append(label);
    return li;
  }));
  if (!rows.length) {
    const li = document.createElement("li");
    li.className = "muted";
    li.textContent = q ? "No site matches." : "No cookies in this profile.";
    list.append(li);
  }
}

async function loadSites(profile) {
  signinsResult("Reading Chrome's cookie list…", "pending");
  try {
    signins.sites = await api("SignInSites", profile);
    signins.ticked = new Set(signins.sites.filter((s) => s.ticked).map((s) => s.site));
    signinsResult("", "");
  } catch (err) {
    signins.sites = [];
    signinsResult(String(err?.message || err), "error");
  }
  renderSites();
}

async function loadSignIns() {
  const view = await api("SignIns");
  $("signins-unsupported").hidden = view.supported;
  $("signins-body").hidden = !view.supported;
  if (!view.supported) {
    $("signins-unsupported").textContent = view.error || "Sign-ins need Chrome on macOS.";
    return;
  }
  $("signins-profile").replaceChildren(...view.profiles.map((p) => {
    const o = document.createElement("option");
    o.value = p.dir;
    o.textContent = p.name === p.dir ? p.dir : `${p.name} (${p.dir})`;
    return o;
  }));
  $("signins-profile").value = view.profile;
  $("signins-auto").checked = view.autoSync;
  await loadSites(view.profile);
  for (const s of view.sites) signins.ticked.add(s); // saved sites with no cookies left stay ticked
}

async function saveSignIns() {
  const view = await api("SaveSignIns", $("signins-profile").value, [...signins.ticked], $("signins-auto").checked);
  if (view.error) signinsResult(view.error, "warn");
  return view;
}

function describeSync(r) {
  const sites = r.sites.length === 1 ? "1 site" : `${r.sites.length} sites`;
  let text = `Synced ${r.cookies} cookies for ${sites}.`;
  if (r.failed?.length) text += " Failed: " + r.failed.map((f) => `${f.site} (${f.reason})`).join(", ") + ".";
  const skipped = Object.entries(r.skipped || {}).map(([why, n]) => `${n} ${why}`);
  if (skipped.length) text += " Skipped: " + skipped.join(", ") + ".";
  return [text, r.failed?.length ? "warn" : "ok"];
}

async function signinsRun(label, fn) {
  signinsBusy(true);
  signinsResult(label, "pending");
  try {
    await fn();
  } catch (err) {
    signinsResult(String(err?.message || err), "error");
  } finally {
    signinsBusy(false);
  }
}

$("signins-profile").addEventListener("change", () => loadSites($("signins-profile").value));
$("signins-filter").addEventListener("input", renderSites);

$("signins-form").addEventListener("submit", (e) => {
  e.preventDefault();
  signinsRun("Saving…", async () => {
    const view = await saveSignIns();
    if (!view.error) signinsResult(view.sites.length ? `Saved ${view.sites.length} sites. Sync now copies them.` : "Saved. No sites are shared.", "ok");
  });
});

$("signins-auto").addEventListener("change", () => signinsRun("Saving…", async () => {
  const view = await saveSignIns();
  if (!view.error) signinsResult(view.autoSync ? "Auto-sync is on." : "Auto-sync is off.", "ok");
}));

// macOS asks for Keychain access to "Chrome Safe Storage" on the first sync.
$("signins-sync").addEventListener("click", () => signinsRun("Syncing… (allow Keychain access if macOS asks)", async () => {
  await saveSignIns();
  signinsResult(...describeSync(await api("SyncSignIns")));
  Events.Emit("signins");
}));

$("signins-remove").addEventListener("click", () => signinsRun("Removing…", async () => {
  const r = await api("RemoveSignIns");
  const failed = r.failed?.length ? " Failed: " + r.failed.map((f) => f.site).join(", ") + "." : "";
  signinsResult(`Removed ${r.cookies} cookies for ${r.sites.length} sites from the agent computer.${failed}`, failed ? "warn" : "ok");
  Events.Emit("signins");
}));

loadSignIns().catch((err) => signinsResult(String(err?.message || err), "error"));
