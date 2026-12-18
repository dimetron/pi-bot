// Command pibot is the desktop app (macOS first, also Linux and Windows) for
// the pi-bot agent team: agent list and chat, an agent panel with each agent's
// schedules, runs and files, the agent computer's screen, and a menu bar / tray
// item with notifications for finished scheduled runs. Agents stay in kagent on
// the k3s box; the app reaches the controller over Tailscale as gRPC-Web (see
// internal/kagent).
package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"github.com/dimetron/pi-bot/internal/desktop"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/sessionlog"
	"github.com/dimetron/pi-bot/internal/settings"
	"github.com/dimetron/pi-bot/internal/sshproxy"
	"github.com/dimetron/pi-bot/internal/watch"
)

//go:embed frontend
var frontend embed.FS

//go:embed tray.png
var trayIcon []byte

// appIcon is the colour icon for the Linux/Windows tray and window, where a
// black template icon would vanish on a dark panel.
//
//go:embed appicon.png
var appIcon []byte

func main() {
	urlFlag := flag.String("url", "", "kagent UI origin (gRPC-Web under /api); overrides PIBOT_KAGENT_URL and the profile in Settings")
	proxyFlag := flag.String("proxy", "", "with -url or PIBOT_KAGENT_URL: none, system or a proxy URL (http://, https://, socks5://host:port); overrides PIBOT_KAGENT_PROXY")
	poll := flag.Duration("poll", time.Minute, "how often to check scheduled runs")
	flag.Parse()
	settingsPath, err := settings.Path()
	if err != nil {
		log.Printf("settings: %v", err)
	}
	ep, err := endpoint(*urlFlag, *proxyFlag, settingsPath)
	if err != nil {
		log.Fatal(err)
	}
	url := ep.url
	log.Printf("kagent endpoint %s (from %s%s)", url, ep.source, viaProxy(ep.proxy))
	ssh := sshproxy.New(sshproxy.Path()) // tunnels for SSH proxies (spec 114)
	defer ssh.Close()
	rt, err := desktop.Transport(ep.proxy, ssh)
	if err != nil {
		log.Fatal(err)
	}

	assets, err := fs.Sub(frontend, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	token := os.Getenv("KAGENT_TOKEN")
	client := kagent.NewScoped(url, token, url, kagent.DefaultURL)
	client.SetEndpoint(url, rt)
	notifier := notifications.New()

	var app *application.App
	emit := func(name string, data any) {
		if app != nil {
			app.Event.Emit(name, data)
		}
	}
	var tray *trayMenu
	watcher := watch.New(client, func(a watch.Alert) {
		emit("alert", a)
		tray.refreshAlerts()
		title := a.Agent.Name
		if a.State != "SUCCEEDED" {
			title += " · " + a.State
		}
		err := notifier.SendNotification(notifications.NotificationOptions{
			ID: a.ID, Title: title, Subtitle: a.Schedule, Body: a.Summary, ThreadID: a.Agent.Name,
			Data: map[string]any{"namespace": a.Agent.Namespace, "name": a.Agent.Name, "sessionId": a.SessionID, "alertId": a.ID},
		})
		if err != nil {
			log.Printf("notification: %v", err)
		}
	})
	svc := desktop.New(client, url, watcher, emit)
	desktop.SetSessionLog(svc, sessionlog.New(sessionlog.Root())) // spec 111
	if settingsPath != "" {
		svc.ConfigureSettings(desktop.SettingsConfig{
			Path: settingsPath, Source: ep.source, Default: kagent.DefaultURL, Profile: ep.profile, Proxy: ep.proxy, SSH: ssh,
			Dial: func(u string, rt http.RoundTripper) desktop.API {
				c := kagent.NewScoped(u, token, url, kagent.DefaultURL)
				c.SetEndpoint(u, rt)
				return c
			},
		})
	}

	app = application.New(application.Options{
		Name:        "pi-bot",
		Description: "Personal agent team on kagent",
		Icon:        appIcon,
		Services:    []application.Service{application.NewService(svc), application.NewService(notifier)},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		Mac:         application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
	})

	// The native window appearance is a create-time option in Wails, so a
	// theme picked later reaches the title bar on the next launch (spec 117).
	theme := svc.Theme()
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "pi-bot", Width: 1180, Height: 780, MinWidth: 760, MinHeight: 520, URL: "/",
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInset,
			InvisibleTitleBarHeight: 44,
			Backdrop:                application.MacBackdropTranslucent,
			Appearance:              macAppearance(theme),
		},
		Windows: application.WindowsWindow{Theme: windowsTheme(theme)},
	})
	// Download in the Markdown preview (spec 116).
	desktop.SetSaveDialog(svc, func(name string) (string, error) {
		return app.Dialog.SaveFile().SetFilename(name).CanCreateDirectories(true).AttachToWindow(win).PromptForSingleSelection()
	})
	// Closing the window keeps the app in the menu bar.
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		win.Hide()
		e.Cancel()
	})
	show := func() {
		win.Show()
		win.Focus()
	}

	// Settings opens in its own small window, created on first use.
	var settingsWin *application.WebviewWindow
	openSettings := func() {
		application.InvokeAsync(func() {
			if settingsWin == nil {
				settingsWin = app.Window.NewWithOptions(application.WebviewWindowOptions{
					Name: "settings", Title: "pi-bot Settings", Width: 580, Height: 740, MinWidth: 460, MinHeight: 420,
					URL:     "/settings.html",
					Mac:     application.MacWindow{Appearance: macAppearance(svc.Theme())},
					Windows: application.WindowsWindow{Theme: windowsTheme(svc.Theme())},
				})
				settingsWin.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
					settingsWin.Hide()
					e.Cancel()
				})
			}
			settingsWin.Show()
			settingsWin.Focus()
		})
	}
	app.Event.On("open-settings", func(*application.CustomEvent) { openSettings() })

	// The agent computer's screen is a split pane in the main window (spec
	// 103): the frontend draws it from a single-use ticket. showComputer brings
	// the main window up and opens the pane; with no token, Settings opens.
	showComputer := func() {
		if _, err := desktop.AgentComputerLink(svc); err != nil {
			openSettings() // no token yet: Settings has the field
			return
		}
		application.InvokeAsync(func() {
			show()
			emit("show-agent-computer", nil)
		})
	}

	// "Pop out" opens the viewer page in a window of its own instead.
	// desktop-gw forbids framing (frame-ancestors 'self'), so it loads as a
	// top-level page. Closing the window ends that screen stream.
	var computerWin *application.WebviewWindow
	popOutComputer := func() {
		link, err := desktop.AgentComputerLink(svc)
		if err != nil {
			openSettings() // no token yet: Settings has the field
			return
		}
		application.InvokeAsync(func() {
			if computerWin == nil {
				computerWin = app.Window.NewWithOptions(application.WebviewWindowOptions{
					Name: "agent-computer", Title: "Agent computer", URL: link,
					Width: 1296, Height: 860, MinWidth: 640, MinHeight: 440,
					BackgroundColour: application.NewRGB(17, 17, 17),
				})
				win := computerWin
				win.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
					application.InvokeAsync(func() {
						if computerWin == win {
							computerWin = nil
						}
					})
				})
			}
			computerWin.Show()
			computerWin.Focus()
		})
	}
	// "Open in browser" also stays in Go, so the token never reaches the webview.
	browserComputer := func() {
		link, err := desktop.AgentComputerLink(svc)
		if err != nil {
			openSettings()
			return
		}
		_ = app.Browser.OpenURL(link)
	}
	app.Event.On("open-agent-computer", func(*application.CustomEvent) { showComputer() })
	app.Event.On("browser-agent-computer", func(*application.CustomEvent) { browserComputer() })
	app.Event.On("popout-agent-computer", func(*application.CustomEvent) { popOutComputer() })
	app.Event.On(desktop.SettingsEvent, func(*application.CustomEvent) {
		go tray.refreshAgents()
		go tray.refreshAlerts() // the watcher dropped the old server's alerts
	})

	tray = newTrayMenu(app, svc, watcher, show)
	tray.openSettings = openSettings
	tray.openComputer = showComputer
	app.Event.On(desktop.AgentsEvent, func(*application.CustomEvent) { go tray.refreshAgents() })
	notifier.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil {
			return
		}
		show()
		emit("open-session", r.Response.UserInfo)
	})

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			if ok, err := notifier.RequestNotificationAuthorization(); err != nil || !ok {
				log.Printf("notifications not authorized (ok=%v err=%v); is the app running from a bundle?", ok, err)
			}
		}()
		go tray.refreshAgents()
		go watcher.Run(app.Context(), *poll)
	})

	err = app.Run()
	ssh.Close() // log.Fatal skips defers
	if err != nil {
		log.Fatal(err)
	}
}

// trayMenu owns the menu bar item.
type trayMenu struct {
	app     *application.App
	svc     *desktop.Service
	watcher *watch.Watcher
	show    func()
	tray    *application.SystemTray
	// openSettings shows the Settings window; openComputer the agent computer's screen pane.
	openSettings func()
	openComputer func()

	mu     sync.Mutex
	agents []kagent.Agent
}

func newTrayMenu(app *application.App, svc *desktop.Service, w *watch.Watcher, show func()) *trayMenu {
	t := &trayMenu{app: app, svc: svc, watcher: w, show: show, tray: app.SystemTray.New()}
	if runtime.GOOS == "darwin" {
		t.tray.SetTemplateIcon(trayIcon)
	} else {
		t.tray.SetIcon(appIcon)
	}
	t.tray.SetTooltip("pi-bot")
	t.rebuild()
	return t
}

func (t *trayMenu) refreshAgents() {
	agents, err := t.svc.Agents()
	if err != nil {
		log.Printf("tray: list agents: %v", err)
		return
	}
	t.mu.Lock()
	t.agents = agents
	t.mu.Unlock()
	t.rebuild()
}

func (t *trayMenu) refreshAlerts() {
	if t != nil {
		t.rebuild()
	}
}

func (t *trayMenu) rebuild() {
	t.mu.Lock()
	agents := append([]kagent.Agent(nil), t.agents...)
	t.mu.Unlock()
	unread := t.watcher.Unread()

	application.InvokeAsync(func() {
		label, tip := "", "pi-bot"
		if unread > 0 {
			label = strconv.Itoa(unread)
			tip = "pi-bot · " + label + " new"
		}
		// The count label is a macOS menu bar feature. Elsewhere the tooltip
		// carries it, and on Linux Wails v3.1.0 SetLabel dereferences nil D-Bus
		// props when no StatusNotifier host is running (plain GNOME), crashing the app.
		if runtime.GOOS == "darwin" {
			t.tray.SetLabel(label)
		}
		t.tray.SetTooltip(tip)

		m := t.app.NewMenu()
		m.Add("Open pi-bot").OnClick(func(*application.Context) { t.show() })
		m.AddSeparator()
		var pinned []kagent.Agent
		for _, a := range agents {
			if a.Pinned {
				pinned = append(pinned, a)
			}
		}
		addAgent := func(menu *application.Menu, a kagent.Agent) {
			name := a.DisplayName
			if !a.Ready {
				name += " (not ready)"
			}
			menu.Add(name).OnClick(func(*application.Context) {
				t.show()
				t.app.Event.Emit("open-agent", a.Ref)
			})
		}
		for _, a := range pinned {
			addAgent(m, a)
		}
		if len(agents) > 0 {
			// Every agent, one submenu per sidebar group, groups and agents
			// sorted by name (pinned ones also stay above for quick access).
			all := m.AddSubmenu("All agents")
			for _, g := range groupAgents(agents) {
				sub := all.AddSubmenu(g.name)
				for _, a := range g.agents {
					addAgent(sub, a)
				}
			}
		}
		m.AddSeparator()
		alerts := "Alerts"
		if unread > 0 {
			alerts += " (" + strconv.Itoa(unread) + " new)"
		}
		m.Add(alerts).OnClick(func(*application.Context) {
			t.show()
			t.app.Event.Emit("open-alerts", nil)
		})
		m.Add("Refresh agents").OnClick(func(*application.Context) { go t.refreshAgents() })
		m.AddSeparator()
		m.Add("Agent computer…").OnClick(func(*application.Context) { t.openComputer() })
		m.Add("Settings…").OnClick(func(*application.Context) { t.openSettings() })
		m.Add("Quit pi-bot").OnClick(func(*application.Context) { t.app.Quit() })
		t.tray.SetMenu(m)
	})
}

type agentGroup struct {
	name   string
	agents []kagent.Agent
}

// groupAgents buckets agents by sidebar group; groups and the agents in each
// are sorted by name, case-insensitively.
func groupAgents(agents []kagent.Agent) []agentGroup {
	byName := map[string]*agentGroup{}
	var out []*agentGroup
	for _, a := range agents {
		g := byName[a.Group]
		if g == nil {
			g = &agentGroup{name: a.Group}
			byName[a.Group] = g
			out = append(out, g)
		}
		g.agents = append(g.agents, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	groups := make([]agentGroup, len(out))
	for i, g := range out {
		sort.SliceStable(g.agents, func(x, y int) bool {
			return strings.ToLower(g.agents[x].DisplayName) < strings.ToLower(g.agents[y].DisplayName)
		})
		groups[i] = *g
	}
	return groups
}

// launch is the kagent server chosen at start-up.
type launch struct {
	url, source string // source: flag, env, profile or default
	profile     string // profile id, "" for flag and env
	proxy       settings.Proxy
}

// endpoint picks the kagent server: the -url flag, then PIBOT_KAGENT_URL
// (both with -proxy, else PIBOT_KAGENT_PROXY, else the system proxy), then
// the active profile, then the built-in default (spec 113). It also says
// which one won, so the UI can explain why a saved profile is not in use.
func endpoint(flagURL, flagProxy, settingsPath string) (launch, error) {
	override, source := flagURL, "flag"
	if override == "" {
		override, source = os.Getenv("PIBOT_KAGENT_URL"), "env"
	}
	if override != "" {
		proxy, err := parseProxy(or(flagProxy, os.Getenv("PIBOT_KAGENT_PROXY")))
		return launch{url: override, source: source, proxy: proxy}, err
	}
	var saved settings.Settings
	if settingsPath != "" {
		var err error
		if saved, err = settings.Load(settingsPath); err != nil {
			log.Printf("settings: %v", err)
		}
	}
	if p, ok := saved.Profile(saved.ActiveProfile); ok {
		return launch{url: p.KagentURL, source: "profile", profile: p.ID, proxy: p.Proxy}, nil
	}
	if saved.ActiveProfile != "" {
		log.Printf("settings: active profile %q is gone, using the default", saved.ActiveProfile)
	}
	return launch{url: kagent.DefaultURL, source: "default", profile: settings.DefaultProfile, proxy: saved.DefaultProxy}, nil
}

// parseProxy reads -proxy / PIBOT_KAGENT_PROXY: none (or empty), system,
// ssh://[user@]host[:port] (spec 114) or a proxy URL.
func parseProxy(raw string) (settings.Proxy, error) {
	switch raw = strings.TrimSpace(raw); raw {
	case "", settings.ProxyNone:
		return settings.Proxy{Mode: settings.ProxyNone}, nil
	case settings.ProxySystem:
		return settings.Proxy{Mode: settings.ProxySystem}, nil
	}
	mode := settings.ProxyCustom
	if strings.HasPrefix(raw, "ssh://") {
		mode = settings.ProxySSH
	}
	p, err := settings.NormalizeProxy(settings.Proxy{Mode: mode, URL: raw})
	if err != nil {
		return p, fmt.Errorf("proxy: %w", err)
	}
	return p, nil
}

func viaProxy(p settings.Proxy) string {
	if h := p.Host(); h != "" {
		return ", via proxy " + h
	}
	if p.Kind() == settings.ProxyNone {
		return ", no proxy"
	}
	return ""
}

func or(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

// macAppearance and windowsTheme map a saved theme (spec 117) to the
// native window appearance; System leaves it to the OS.
func macAppearance(theme string) application.MacAppearanceType {
	switch theme {
	case settings.ThemeLight:
		return application.NSAppearanceNameAqua
	case settings.ThemeDark:
		return application.NSAppearanceNameDarkAqua
	}
	return application.DefaultAppearance
}

func windowsTheme(theme string) application.Theme {
	switch theme {
	case settings.ThemeLight:
		return application.Light
	case settings.ThemeDark:
		return application.Dark
	}
	return application.SystemDefault
}
