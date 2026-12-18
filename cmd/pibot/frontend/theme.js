// Light / Dark theme (spec 117). style.css keys its dark rules on
// <html data-theme="dark">; this module sets that attribute from the saved
// choice, or from the OS while the choice is System, and follows changes
// made in Settings (the "theme" event) in every window.
import { Call, Events } from "/wails/runtime.js";

const os = matchMedia("(prefers-color-scheme: dark)");
let pref = "system";

function paint() {
  const root = document.documentElement;
  root.dataset.theme = pref === "system" ? (os.matches ? "dark" : "light") : pref;
  if (pref === "system") delete root.dataset.themeForced;
  else root.dataset.themeForced = "";
}

// applyTheme sets the choice: "system", "light" or "dark".
export function applyTheme(p) {
  pref = p === "light" || p === "dark" ? p : "system";
  paint();
}

// isDark tells what is shown now, e.g. for Mermaid's palette.
export const isDark = () => document.documentElement.dataset.theme === "dark";

export const themePref = () => pref;

paint(); // the OS until the saved choice arrives
os.addEventListener("change", paint);
Events.On("theme", (e) => applyTheme(e.data));
Call.ByName("github.com/dimetron/pi-bot/internal/desktop.Service.Theme").then(applyTheme).catch(() => {});
