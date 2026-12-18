package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/cronphrase"
	"github.com/dimetron/pi-bot/internal/kagent"
)

// The agent panel: what an agent did (runs), will do (schedules), where it
// runs (its chat's Substrate actor) and what it produced (library).

// Panel is the Activity tab.
type Panel struct {
	Runs     []Run      `json:"runs"`
	Upcoming []Upcoming `json:"upcoming"`
}

// Run is one finished or running scheduled run.
type Run struct {
	Schedule  string    `json:"schedule"`
	SessionID string    `json:"sessionId,omitempty"`
	State     string    `json:"state"`
	Manual    bool      `json:"manual,omitempty"`
	At        time.Time `json:"at"`
	Failure   string    `json:"failure,omitempty"`
}

// Upcoming is one of the agent's schedules.
type Upcoming struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	When     string    `json:"when"` // "Weekdays at 11:00"
	TimeZone string    `json:"timeZone"`
	Paused   bool      `json:"paused"`
	NextRun  time.Time `json:"nextRun"`
	// For the expanded row in the Schedules tab (spec 100).
	Cron   string `json:"cron"`
	Prompt string `json:"prompt"`
}

const panelRuns = 20

func (s *Service) AgentPanel(namespace, name string) (Panel, error) {
	ctx, cancel := timeout()
	defer cancel()
	agent := kagent.Ref{Namespace: namespace, Name: name}
	all, err := s.api.Schedules(ctx)
	if err != nil {
		return Panel{}, err
	}
	p := Panel{Runs: []Run{}, Upcoming: []Upcoming{}}
	var mine []kagent.Schedule
	for _, sc := range all {
		if sc.Agent == agent {
			mine = append(mine, sc)
			p.Upcoming = append(p.Upcoming, Upcoming{ID: sc.ID, Name: sc.Name, When: cronphrase.Describe(sc.Cron),
				TimeZone: sc.TimeZone, Paused: sc.Paused, NextRun: sc.NextRun, Cron: sc.Cron, Prompt: sc.Prompt})
		}
	}
	// Active first, each group by next run, then name.
	sort.SliceStable(p.Upcoming, func(i, j int) bool {
		a, b := p.Upcoming[i], p.Upcoming[j]
		if a.Paused != b.Paused {
			return !a.Paused
		}
		if !a.NextRun.Equal(b.NextRun) {
			return a.NextRun.Before(b.NextRun)
		}
		return a.Name < b.Name
	})

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, sc := range mine {
		wg.Go(func() {
			ex, err := s.api.Executions(ctx, sc.ID, 10)
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, e := range ex {
				p.Runs = append(p.Runs, Run{Schedule: sc.Name, SessionID: e.SessionID, State: e.State, Manual: e.Manual, At: e.CreatedAt, Failure: e.Failure})
			}
		})
	}
	wg.Wait()
	sort.Slice(p.Runs, func(i, j int) bool { return p.Runs[i].At.After(p.Runs[j].At) })
	if len(p.Runs) > panelRuns {
		p.Runs = p.Runs[:panelRuns]
	}
	return p, nil
}

// Computer is the Substrate actor behind one chat.
type Computer struct {
	SessionID   string              `json:"sessionId"`
	State       string              `json:"state"`       // READY, SUSPENDED, CREATING, FAILED, ...
	Actor       string              `json:"actor"`       // the sandbox: Substrate actor "session-<id>"
	Checkpoints []kagent.Checkpoint `json:"checkpoints"` // newest first
}

// SessionComputer reports the actor of a chat and its checkpoints. There is
// no sleep/wake action: the controller on k3s (v1.0.0-alpha17-76) answers
// SuspendSession and ResumeSession with Unimplemented, so Substrate's own
// idle suspend is the only way an actor sleeps (checked 2026-11-14).
func (s *Service) SessionComputer(sessionID string) (Computer, error) {
	ctx, cancel := timeout()
	defer cancel()
	info, err := s.api.SessionInfo(ctx, sessionID)
	if err != nil {
		return Computer{SessionID: sessionID}, err
	}
	c := Computer{SessionID: sessionID, State: info.State, Actor: info.Actor}
	c.Checkpoints, err = s.api.Checkpoints(ctx, sessionID)
	return c, err
}

// CheckpointSession saves the chat at its latest turn (transcript and actor
// snapshot) and waits until the checkpoint is ready.
func (s *Service) CheckpointSession(namespace, name, sessionID string) (kagent.Checkpoint, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cp, err := s.api.CreateCheckpoint(ctx, kagent.Ref{Namespace: namespace, Name: name}, sessionID, newID())
	if err != nil {
		return cp, err
	}
	if cp.State == "CREATING" {
		cp, err = s.api.WaitCheckpoint(ctx, cp.ID)
	}
	if err == nil && cp.State != "READY" {
		err = fmt.Errorf("checkpoint %s: %s", strings.ToLower(cp.State), cp.Failure)
	}
	return cp, err
}

// CloneSession forks the chat into a new one that starts where this one is
// now: it checkpoints the latest turn and forks that checkpoint. The clone is named "<title> (clone)"; its id is
// returned so the UI can open it.
func (s *Service) CloneSession(namespace, name, sessionID, title string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cp, err := s.CheckpointSession(namespace, name, sessionID)
	if err != nil {
		return "", err
	}
	id, err := s.api.ForkSession(ctx, cp.ID, newID())
	if err != nil {
		return "", err
	}
	if title = strings.TrimSpace(title); title == "" {
		title = "Chat"
	}
	clone := title + " (clone)"
	if err := s.api.RenameSession(ctx, id, clone); err != nil {
		return id, nil // the fork exists; a default name is not worth failing for
	}
	s.mu.Lock()
	s.titles[id] = clone
	s.mu.Unlock()
	return id, nil
}

// LibraryItem is a link, file or media item found in an agent's chats.
type LibraryItem struct {
	Kind      string    `json:"kind"` // link, file, media
	Name      string    `json:"name"`
	URL       string    `json:"url,omitempty"`  // opens in the browser
	Path      string    `json:"path,omitempty"` // a file in the agent's workspace
	Via       string    `json:"via,omitempty"`  // how it was found: "Write", "file part", "mentioned"
	SessionID string    `json:"sessionId"`
	Chat      string    `json:"chat"`
	At        time.Time `json:"at"`
	// Image is a data: URL for screenshots and other images a tool returned.
	Image string `json:"image,omitempty"`
	id    string // de-duplication key for items without a URL or path
}

// libraryImages caps the screenshots sent to the UI: each is an inline data URL.
const libraryImages = 30

const librarySessions = 15

// Library collects links and files from the agent's most recent chats. kagent
// has no API for an agent's workspace, so this is what the chats show: file
// parts, files the agent wrote or edited with its tools, workspace paths it
// mentioned, and links.
func (s *Service) Library(namespace, name string) ([]LibraryItem, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	agent := kagent.Ref{Namespace: namespace, Name: name}
	sessions, err := s.api.Sessions(ctx, agent)
	if err != nil {
		return nil, err
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt) })
	if len(sessions) > librarySessions {
		sessions = sessions[:librarySessions]
	}
	s.nameSessions(ctx, agent, sessions)

	found := make([][]LibraryItem, len(sessions))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i, sess := range sessions {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			msgs, err := s.api.History(ctx, agent, sess.ID)
			if err == nil {
				found[i] = libraryItems(msgs, sess)
			}
		})
	}
	wg.Wait()

	seen := map[string]bool{}
	out := []LibraryItem{}
	for _, items := range found {
		for _, it := range items {
			key := it.Kind + "\x00" + it.URL + it.Path + it.Name + it.id
			if !seen[key] {
				seen[key] = true
				out = append(out, it)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	kept, images := out[:0], 0
	for _, it := range out {
		if it.Image != "" {
			if images++; images > libraryImages {
				continue
			}
		}
		kept = append(kept, it)
	}
	return kept, nil
}

var (
	linkRe = regexp.MustCompile(`https?://[^\s<>()\[\]"'` + "`" + `]+`)
	// Paths in an agent's workspace, as agents write them in replies.
	pathRe   = regexp.MustCompile(`(?:^|[\s(\[` + "`" + `'"])(/(?:data|workspace|home|tmp)/[\w.@+-]+(?:/[\w.@+-]+)*\.[A-Za-z0-9]{1,8})\b`)
	mediaExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".mp4": true, ".mov": true, ".webm": true, ".mp3": true, ".wav": true}
	// Tools whose file_path argument is a file the agent produced.
	writeTools = map[string]bool{"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true, "write_file": true, "create_or_update_file": true}
)

func libraryItems(msgs []chat.Message, sess kagent.Session) []LibraryItem {
	var out []LibraryItem
	add := func(it LibraryItem, at time.Time) {
		it.SessionID, it.Chat, it.At = sess.ID, sess.Name, at
		if at.IsZero() {
			it.At = sess.UpdatedAt
		}
		out = append(out, it)
	}
	for _, m := range msgs {
		for _, f := range m.Files {
			kind := "file"
			if strings.HasPrefix(f.MediaType, "image/") || strings.HasPrefix(f.MediaType, "video/") || mediaExt[strings.ToLower(path.Ext(f.Name))] {
				kind = "media"
			}
			// The URL comes from the agent and goes to the OS opener: only web
			// links. Anything else (file:, smb:, app schemes) opens the chat instead.
			u := f.URL
			if l := strings.ToLower(u); !strings.HasPrefix(l, "https://") && !strings.HasPrefix(l, "http://") {
				u = ""
			}
			add(LibraryItem{Kind: kind, Name: f.Name, URL: u, Via: "file part"}, m.Time)
		}
		if m.Tool != nil {
			for i, img := range m.Tool.Images {
				add(LibraryItem{Kind: "media", Name: "Screenshot from " + m.Tool.Name, Via: m.Tool.Name,
					Image: "data:" + img.MediaType + ";base64," + img.Data, id: m.Tool.CallID + "#" + strconv.Itoa(i)}, m.Time)
			}
		}
		if m.Tool != nil && writeTools[m.Tool.Name] {
			var args map[string]any
			if json.Unmarshal([]byte(m.Tool.Args), &args) == nil {
				for _, k := range []string{"file_path", "notebook_path", "path"} {
					if p, ok := args[k].(string); ok && p != "" {
						add(fileItem(p, m.Tool.Name), m.Time)
						break
					}
				}
			}
		}
		if m.Text == "" {
			continue
		}
		for _, u := range linkRe.FindAllString(m.Text, -1) {
			u = strings.TrimRight(u, ".,;:!?*_")
			kind := "link"
			if mediaExt[strings.ToLower(path.Ext(u))] {
				kind = "media"
			}
			add(LibraryItem{Kind: kind, Name: linkName(u), URL: u, Via: "mentioned"}, m.Time)
		}
		if m.Role == chat.RoleAgent {
			for _, mm := range pathRe.FindAllStringSubmatch(m.Text, -1) {
				add(fileItem(mm[1], "mentioned"), m.Time)
			}
		}
	}
	return out
}

func fileItem(p, via string) LibraryItem {
	kind := "file"
	if mediaExt[strings.ToLower(path.Ext(p))] {
		kind = "media"
	}
	return LibraryItem{Kind: kind, Name: path.Base(p), Path: p, Via: via}
}

// linkName is the host and path of a URL, without the scheme.
func linkName(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	return strings.TrimSuffix(u, "/")
}
