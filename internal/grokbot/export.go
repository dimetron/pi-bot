package grokbot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Export writes the account's full history to out: one folder per bot with
// system-prompt.md, sessions/*.md, routines.md, files.md, skills.md and raw
// JSON, plus _shared/ and a README.
//
// This is the server-side counterpart of scripts/grok-bot-backup, which reads
// only the app's local cache and therefore misses older sessions and every
// routine prompt.
func (c *Client) Export(ctx context.Context, out string, opts ExportOptions) (*ExportSummary, error) {
	agents, err := c.Agents(ctx)
	if err != nil {
		return nil, err
	}
	if opts.OnlyAgent != "" {
		want := strings.ToLower(opts.OnlyAgent)
		var kept []Agent
		for _, a := range agents {
			if strings.Contains(strings.ToLower(a.Name), want) {
				kept = append(kept, a)
			}
		}
		if len(kept) == 0 {
			return nil, fmt.Errorf("no bot matches %q", opts.OnlyAgent)
		}
		agents = kept
	}
	sort.SliceStable(agents, func(i, j int) bool {
		return strings.ToLower(agents[i].Name) < strings.ToLower(agents[j].Name)
	})

	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	shared := filepath.Join(out, "_shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		return nil, err
	}

	summary := &ExportSummary{Generated: Now()}
	used := map[string]bool{}

	for _, a := range agents {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		name := safeName(a.Name)
		if used[name] {
			name = fmt.Sprintf("%s (%s)", name, prefix(a.UUID(), 8))
		}
		used[name] = true
		dir := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Join(dir, "sessions"), 0o755); err != nil {
			return summary, err
		}
		if err := os.MkdirAll(filepath.Join(dir, "raw"), 0o755); err != nil {
			return summary, err
		}

		bot := BotSummary{Name: a.Name, UUID: a.UUID()}
		if err := c.exportAgent(ctx, dir, a, opts, &bot); err != nil {
			return summary, fmt.Errorf("%s: %w", a.Name, err)
		}
		summary.Bots = append(summary.Bots, bot)
		summary.Entries += bot.Entries
		summary.Sessions += bot.Sessions
		summary.Routines += bot.Routines
		summary.Files += bot.Files
		summary.Skills += bot.Skills
	}

	if opts.SkipShared {
		return summary, nil
	}
	if err := c.exportShared(ctx, shared, summary); err != nil {
		return summary, err
	}
	if err := writeREADME(out, summary); err != nil {
		return summary, err
	}
	return summary, nil
}

// ExportOptions tunes what an Export fetches.
type ExportOptions struct {
	TimeZone     string // passed to ListGrokBotAgentRoutines; empty uses the account's
	SkipShared   bool   // skip account-wide skills, memories and templates
	SkipRoutines bool   // skip per-bot routines
	OnlyAgent    string // export only the bot whose name contains this, case-insensitive
	PageSize     int    // transcript page size; the server caps it at 100
}

// ExportSummary is what Export produced.
type ExportSummary struct {
	Generated time.Time
	Bots      []BotSummary
	Entries   int
	Sessions  int
	Routines  int
	Files     int
	Skills    int
}

// BotSummary is the per-bot row of the export.
type BotSummary struct {
	Name     string
	UUID     string
	Entries  int
	Sessions int
	Routines int
	Files    int
	Skills   int
}

func (c *Client) exportAgent(ctx context.Context, dir string, a Agent, opts ExportOptions, bot *BotSummary) error {
	// History. Page size 100 is what the server returns per call.
	entries, err := c.AllTranscripts(ctx, a.UUID(), opts.PageSize)
	if err != nil {
		return fmt.Errorf("transcripts: %w", err)
	}
	var dec []decoded
	for _, e := range entries {
		b, err := e.DecodedBody()
		if err != nil {
			// A body that will not decode is kept in raw/ rather than dropped.
			dec = append(dec, decoded{wire: e})
			continue
		}
		dec = append(dec, decoded{wire: e, body: b})
	}
	sort.SliceStable(dec, func(i, j int) bool {
		if dec[i].body.TimestampMs != dec[j].body.TimestampMs {
			return dec[i].body.TimestampMs < dec[j].body.TimestampMs
		}
		return dec[i].wire.Seq < dec[j].wire.Seq
	})
	bot.Entries = len(dec)

	var routines []Routine
	if !opts.SkipRoutines {
		routines, err = c.Routines(ctx, a.UUID(), opts.TimeZone)
		if err != nil {
			return fmt.Errorf("routines: %w", err)
		}
	}
	bot.Routines = len(routines)

	skills, err := c.AgentSkills(ctx, a.UUID())
	if err != nil {
		skills = nil // a bot without skills answers with an empty list, not an error
	}
	bot.Skills = len(skills)

	files, err := c.AgentFiles(ctx, a.UUID())
	if err != nil {
		files = nil
	}
	bot.Files = len(files)

	todos, _ := c.Todos(ctx, a.UUID())
	memories, _ := c.Memories(ctx, a.UUID())

	// Threads, grouped by the id prefix the app uses: t<number>.
	threadOrder, threads := groupThreads(dec)

	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s\n\n", a.Name)
	sb.WriteString("## Description\n\n")
	if a.Description != "" {
		sb.WriteString(a.Description + "\n\n")
	} else if a.Title != "" {
		sb.WriteString(a.Title + "\n\n")
	} else {
		sb.WriteString("_(empty)_\n\n")
	}
	sb.WriteString("> The system prompt is not exposed to the desktop client's API. " +
		"Everything else on this page comes from `aiserver.v1.GrokBotService`.\n\n")

	sb.WriteString("## Settings\n\n| Field | Value |\n|---|---|\n")
	for _, kv := range [][2]string{
		{"id (uuid)", a.UUID()},
		{"legacy id", a.ID},
		{"title", a.Title},
		{"harness", a.Harness},
		{"avatarShape", a.AvatarShape},
		{"avatarColor", a.AvatarColor},
		{"voiceId", a.VoiceID},
		{"voiceSpeed", fmt.Sprint(a.VoiceSpeed)},
		{"voiceLanguage", a.VoiceLang},
		{"origin", a.Origin},
		{"purpose", a.Purpose},
		{"publicDescription", a.PublicDesc},
		{"isGroup", fmt.Sprint(a.IsGroup)},
	} {
		fmt.Fprintf(&sb, "| %s | `%s` |\n", kv[0], kv[1])
	}
	fmt.Fprintf(&sb, "| createdAt | %s |\n| updatedAt | %s |\n",
		formatMs(a.CreatedAtMs), formatMs(a.UpdatedAtMs))

	if len(routines) > 0 {
		sb.WriteString("\n## Routines\n\n")
		for _, r := range routines {
			rec, err := r.ParsedRecord()
			prompt := ""
			if err == nil {
				prompt = rec.Prompt
			}
			fmt.Fprintf(&sb, "### %s\n\n- id: `%s`\n- schedule: `%s`\n- enabled: `%t`\n- next run: %s\n",
				r.Name, r.RoutineID, r.Schedule, r.IsEnabled, formatMs(r.NextRunAtMs))
			if prompt != "" {
				fmt.Fprintf(&sb, "\n%s\n", prompt)
			}
			sb.WriteString("\n")
		}
	}

	if len(todos) > 0 {
		sb.WriteString("## To-dos\n\n")
		for _, t := range todos {
			fmt.Fprintf(&sb, "- [%s] %s (`%s`)\n", t.Status, t.Content, t.ID)
		}
		sb.WriteString("\n")
	}

	if len(memories) > 0 {
		sb.WriteString("## Memories\n\n")
		for _, m := range memories {
			fmt.Fprintf(&sb, "- %s\n", m.Text)
		}
		sb.WriteString("\n")
	}

	if err := writeFile(filepath.Join(dir, "system-prompt.md"), sb.String()); err != nil {
		return err
	}

	// sessions/<date>_thread-<id>.md
	var fileRefs []fileRow
	for _, tid := range threadOrder {
		es := threads[tid]
		var fb strings.Builder
		first, last := es[0].body.TimestampMs, es[0].body.TimestampMs
		for _, e := range es {
			if e.body.TimestampMs < first {
				first = e.body.TimestampMs
			}
			if e.body.TimestampMs > last {
				last = e.body.TimestampMs
			}
		}
		fmt.Fprintf(&fb, "# %s — thread %s\n\n%d entries, %s → %s\n\n---\n\n",
			a.Name, tid, len(es), formatMs(int64(first)), formatMs(int64(last)))
		for _, e := range es {
			who := speaker(e.body)
			body := renderEntry(e.body)
			if ref := attachmentOf(e.body); ref != nil {
				ref.Thread, ref.Time = tid, formatMs(int64(e.body.TimestampMs))
				fileRefs = append(fileRefs, *ref)
			}
			fmt.Fprintf(&fb, "### %s · %s · `%s`\n\n%s\n\n",
				who, formatMs(int64(e.body.TimestampMs)), e.body.ID, body)
		}
		day := "unknown"
		if first > 0 {
			day = time.UnixMilli(int64(first)).Format("2006-01-02")
		}
		if err := writeFile(filepath.Join(dir, "sessions", day+"_thread-"+tid+".md"), fb.String()); err != nil {
			return err
		}
	}
	bot.Sessions = len(threadOrder)

	// routines.md, with the full records
	if len(routines) > 0 {
		var rb strings.Builder
		fmt.Fprintf(&rb, "# %s — routines\n\n", a.Name)
		for _, r := range routines {
			rec, err := r.ParsedRecord()
			fmt.Fprintf(&rb, "## %s\n\n| Field | Value |\n|---|---|\n", r.Name)
			fmt.Fprintf(&rb, "| routine id | `%s` |\n| automation id | `%s` |\n| schedule | `%s` |\n| trigger | %s |\n",
				r.RoutineID, r.AutomationID, r.Schedule, r.TriggerDescription)
			fmt.Fprintf(&rb, "| enabled | `%t` |\n| next run | %s |\n\n", r.IsEnabled, formatMs(r.NextRunAtMs))
			if err == nil && rec.Prompt != "" {
				fmt.Fprintf(&rb, "### Prompt\n\n%s\n\n", rec.Prompt)
			}
			if r.RecordJSON != "" {
				fmt.Fprintf(&rb, "### Raw record\n\n```json\n%s\n```\n\n", indentJSON(r.RecordJSON))
			}
		}
		if err := writeFile(filepath.Join(dir, "routines.md"), rb.String()); err != nil {
			return err
		}
	}

	// files.md
	if len(files) > 0 {
		var fb strings.Builder
		fmt.Fprintf(&fb, "# %s — files\n\n", a.Name)
		fb.WriteString("| Name | Size | Type | Modified | Remote path |\n|---|---|---|---|---|\n")
		for _, f := range files {
			fmt.Fprintf(&fb, "| %s | %d | %s | %s | `%s` |\n",
				f.Name, f.ByteSize, f.MimeType, formatMs(f.ModifiedMs), f.Path)
		}
		if len(fileRefs) > 0 {
			fb.WriteString("\n## Attachments seen in transcripts\n\n")
			fb.WriteString("| Time | Thread | File | Remote path |\n|---|---|---|---|\n")
			for _, r := range fileRefs {
				fmt.Fprintf(&fb, "| %s | %s | %s | `%s` |\n", r.Time, r.Thread, r.Name, r.Path)
			}
		}
		if err := writeFile(filepath.Join(dir, "files.md"), fb.String()); err != nil {
			return err
		}
	}

	// skills.md
	if len(skills) > 0 {
		var kb strings.Builder
		fmt.Fprintf(&kb, "# %s — skills\n\n", a.Name)
		for _, s := range skills {
			fmt.Fprintf(&kb, "## %s\n\n", s.Name)
			if s.Description != "" {
				fmt.Fprintf(&kb, "%s\n\n", s.Description)
			}
			body := s.Body
			if body == "" {
				body = s.Content
			}
			if body != "" {
				fmt.Fprintf(&kb, "```markdown\n%s\n```\n\n", strings.TrimSpace(body))
			}
		}
		if err := writeFile(filepath.Join(dir, "skills.md"), kb.String()); err != nil {
			return err
		}
	}

	// raw/
	if b, err := json.MarshalIndent(a, "", "  "); err == nil {
		if err := writeFile(filepath.Join(dir, "raw", "agent.json"), string(b)); err != nil {
			return err
		}
	}
	if b, err := json.MarshalIndent(entries, "", "  "); err == nil {
		if err := writeFile(filepath.Join(dir, "raw", "transcript.json"), string(b)); err != nil {
			return err
		}
	}
	if len(routines) > 0 {
		if b, err := json.MarshalIndent(routines, "", "  "); err == nil {
			if err := writeFile(filepath.Join(dir, "raw", "routines.json"), string(b)); err != nil {
				return err
			}
		}
	}
	if len(skills) > 0 {
		if b, err := json.MarshalIndent(skills, "", "  "); err == nil {
			if err := writeFile(filepath.Join(dir, "raw", "skills.json"), string(b)); err != nil {
				return err
			}
		}
	}
	if len(memories) > 0 {
		if b, err := json.MarshalIndent(memories, "", "  "); err == nil {
			if err := writeFile(filepath.Join(dir, "raw", "memories.json"), string(b)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) exportShared(ctx context.Context, shared string, s *ExportSummary) error {
	if skills, err := c.UserSkills(ctx); err == nil && len(skills) > 0 {
		var kb strings.Builder
		kb.WriteString("# Account skills\n\n")
		for _, sk := range skills {
			fmt.Fprintf(&kb, "## %s\n\n", sk.Name)
			if sk.Description != "" {
				fmt.Fprintf(&kb, "%s\n\n", sk.Description)
			}
			body := sk.Body
			if body == "" {
				body = sk.Content
			}
			if body != "" {
				fmt.Fprintf(&kb, "```markdown\n%s\n```\n\n", strings.TrimSpace(body))
			}
		}
		if err := writeFile(filepath.Join(shared, "skills.md"), kb.String()); err != nil {
			return err
		}
		if b, err := json.MarshalIndent(skills, "", "  "); err == nil {
			if err := writeFile(filepath.Join(shared, "skills.json"), string(b)); err != nil {
				return err
			}
		}
		s.Skills = len(skills)
	}
	return nil
}

// decoded pairs a wire entry with its parsed body. A body that will not parse
// leaves body zero, so the entry is still written to raw/.
type decoded struct {
	wire Entry
	body TranscriptEntry
}

// groupThreads buckets entries by the app's thread id: the "t<number>" prefix
// of an entry id. Entries without one fall into "misc". Order follows first
// appearance, so a file reads in the order the threads were created.
func groupThreads(dec []decoded) ([]string, map[string][]decoded) {
	var order []string
	threads := map[string][]decoded{}
	for _, e := range dec {
		tid := threadOf(e.body.ID)
		if _, ok := threads[tid]; !ok {
			order = append(order, tid)
		}
		threads[tid] = append(threads[tid], e)
	}
	return order, threads
}

var threadID = regexp.MustCompile(`^t(\d+|b)`)

// threadOf extracts the thread id from an entry id such as "t109s422".
func threadOf(id string) string {
	if m := threadID.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return "misc"
}

// speaker names who produced an entry.
func speaker(e TranscriptEntry) string {
	switch e.Kind {
	case "message":
		if e.Role == "user" || e.Role == "" {
			return "You"
		}
		return titleCase(e.Role)
	case "user-attachment":
		return "You"
	case "event":
		return "Event"
	}
	return "Bot"
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// renderEntry writes one entry as Markdown. Unknown kinds fall back to a JSON
// block so nothing is lost.
func renderEntry(e TranscriptEntry) string {
	switch e.Kind {
	case "message":
		return e.Content
	case "user-attachment":
		return "📎 attachment"
	case "send-message":
		return renderSendMessage(e.Raw)
	case "event":
		return "⚙️ " + renderEvent(e.Raw)
	}
	if len(e.Raw) > 0 {
		return "```json\n" + indentJSON(string(e.Raw)) + "\n```"
	}
	return "_(empty)_"
}

// renderSendMessage handles the bot's outgoing shapes: text, attachment,
// widget, cloud agent, credential and secret requests, connectors.
func renderSendMessage(raw []byte) string {
	var m struct {
		Message json.RawMessage `json:"message"`
	}
	if json.Unmarshal(raw, &m) != nil || len(m.Message) == 0 {
		return "```json\n" + indentJSON(string(raw)) + "\n```"
	}
	var msg struct {
		Type     string `json:"type"`
		Content  string `json:"content"`
		FileName string `json:"file_name"`
		URL      string `json:"url"`
		Title    string `json:"title"`
		BCID     string `json:"bcId"`
		Widget   struct {
			Prompt  string `json:"prompt"`
			Options []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"widget"`
	}
	if err := json.Unmarshal(m.Message, &msg); err != nil {
		return "```json\n" + indentJSON(string(m.Message)) + "\n```"
	}
	switch msg.Type {
	case "text":
		return msg.Content
	case "attachment":
		return fmt.Sprintf("📎 attachment `%s`", msg.FileName)
	case "widget":
		var sb strings.Builder
		fmt.Fprintf(&sb, "🔘 **%s**", msg.Widget.Prompt)
		for _, o := range msg.Widget.Options {
			fmt.Fprintf(&sb, "\n  - %s", o.Label)
		}
		return sb.String()
	case "cursor-agent":
		return fmt.Sprintf("🤖 cloud agent: **%s** `%s`", msg.Title, msg.BCID)
	}
	return "```json\n" + indentJSON(string(m.Message)) + "\n```"
}

func renderEvent(raw []byte) string {
	var ev struct {
		Event struct {
			Type           string `json:"type"`
			Action         string `json:"action"`
			AutomationName string `json:"automationName"`
			AutomationID   string `json:"automationId"`
		} `json:"event"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return "event"
	}
	return fmt.Sprintf("%s %s **%s** (`%s`)", ev.Event.Type, ev.Event.Action,
		ev.Event.AutomationName, ev.Event.AutomationID)
}

// fileRow is an attachment reference found in a transcript.
type fileRow struct {
	Name   string
	Path   string
	Thread string
	Time   string
}

func attachmentOf(e TranscriptEntry) *fileRow {
	var m struct {
		FileName string `json:"file_name"`
		FilePath string `json:"file_path"`
		Message  struct {
			FileName string `json:"file_name"`
			URL      string `json:"url"`
		} `json:"message"`
	}
	if len(e.Raw) == 0 || json.Unmarshal(e.Raw, &m) != nil {
		return nil
	}
	if m.FileName != "" {
		return &fileRow{Name: m.FileName, Path: m.FilePath}
	}
	if m.Message.FileName != "" {
		return &fileRow{Name: m.Message.FileName, Path: m.Message.URL}
	}
	return nil
}

var unsafeChars = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]`)

func safeName(name string) string {
	if s := strings.Trim(unsafeChars.ReplaceAllString(name, "_"), " ."); s != "" {
		return s
	}
	return "unnamed"
}

func prefix(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func formatMs(ms int64) string {
	if ms == 0 {
		return "?"
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}

// indentJSON pretty-prints an embedded JSON string, leaving it alone if it
// will not parse.
func indentJSON(s string) string {
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return s
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return s
	}
	return string(b)
}

func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func writeREADME(out string, s *ExportSummary) error {
	var sb strings.Builder
	fmt.Fprintf(&sb, "# Grok Bot export — %s\n\nServer-side export from `%s` (%s).\n\n",
		s.Generated.Format("2006-01-02 15:04"), DefaultEndpoint, "aiserver.v1.GrokBotService")
	sb.WriteString("| Bot | Entries | Sessions | Routines | Files | Skills |\n|---|---|---|---|---|---|\n")
	for _, b := range s.Bots {
		fmt.Fprintf(&sb, "| [%s](<%s/system-prompt.md>) | %d | %d | %d | %d | %d |\n",
			b.Name, b.Name, b.Entries, b.Sessions, b.Routines, b.Files, b.Skills)
	}
	sb.WriteString("\nThis is the full server-side history, not the app's local cache: transcripts are\n" +
		"paged back to the first entry, and every routine carries its verbatim prompt in\n" +
		"`routines.md` and `raw/routines.json`.\n\n" +
		"The bots' own system prompts are not exposed to the desktop client's API, so\n" +
		"`system-prompt.md` holds the description and settings only.\n")
	return writeFile(filepath.Join(out, "README.md"), sb.String())
}
