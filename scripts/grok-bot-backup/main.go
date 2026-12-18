// Command grok-bot-backup exports Grok Bot local persistence into one folder per bot (Markdown + raw JSON).
//
//	go run ./scripts/grok-bot-backup <out-dir>
//
// It is a Go port of the original Python exporter and writes the same files byte for byte,
// so JSON keeps the source key order and Python's json.dumps(indent=2) formatting.
package main

import (
	"encoding/base32"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

type fileRef struct {
	name, remote, bytes, size any
	thread, time              string
}

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 {
		log.Fatal("usage: go run ./scripts/grok-bot-backup <out-dir>")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	src := filepath.Join(home, "Library", "Application Support", "Grok Bot")
	if err := run(src, os.Args[1], time.Now()); err != nil {
		log.Fatal(err)
	}
}

func decodeKey(fname string) (string, error) {
	s := strings.ToUpper(strings.TrimSuffix(fname, ".blob"))
	s += strings.Repeat("=", (8-len(s)%8)%8)
	b, err := base32.StdEncoding.DecodeString(s)
	return string(b), err
}

// ts formats a millisecond timestamp in local time, "?" when it is missing or zero.
func ts(ms any) string {
	f := number(ms)
	if f == 0 {
		return "?"
	}
	return time.Unix(int64(f/1000), 0).Format("2006-01-02 15:04:05")
}

var unsafeChars = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]`)

func safe(name string) string {
	if s := strings.Trim(unsafeChars.ReplaceAllString(name, "_"), " ."); s != "" {
		return s
	}
	return "unnamed"
}

var threadID = regexp.MustCompile(`^t(\d+|b)`)

func threadOf(e *object) string {
	id, _ := getOr(e, "id", "").(string)
	if m := threadID.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return ""
}

type store struct {
	keys  []string // blob keys in directory order
	blobs map[string]any
	cloud *object
}

func loadStore(dir string) (*store, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	st := &store{blobs: map[string]any{}}
	for _, ent := range ents {
		if !strings.HasSuffix(ent.Name(), ".blob") {
			continue
		}
		key, err := decodeKey(ent.Name())
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ent.Name(), err)
		}
		f, err := os.Open(filepath.Join(dir, ent.Name()))
		if err != nil {
			return nil, err
		}
		v, err := decodeJSON(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ent.Name(), err)
		}
		if _, dup := st.blobs[key]; !dup {
			st.keys = append(st.keys, key)
		}
		st.blobs[key] = get(v, "value")
	}
	return st, nil
}

func (st *store) slice(suffix string) (any, error) {
	for _, k := range st.keys {
		if strings.HasSuffix(k, "."+suffix) {
			return st.blobs[k], nil
		}
	}
	return nil, fmt.Errorf("no blob with suffix %q", suffix)
}

// keysOf returns the last dot-separated segment of every blob key containing marker, in directory order.
func (st *store) keysOf(marker string) []string {
	var out []string
	for _, k := range st.keys {
		if i := strings.LastIndex(k, marker); i >= 0 {
			out = append(out, k[i+len(marker):])
		}
	}
	return out
}

// byLastSegment indexes blobs whose key contains marker by the key's last dot-separated segment.
func (st *store) byLastSegment(marker string) map[string]any {
	out := map[string]any{}
	for _, k := range st.keys {
		if strings.Contains(k, marker) {
			out[k[strings.LastIndex(k, ".")+1:]] = st.blobs[k]
		}
	}
	return out
}

// render returns the speaker, Markdown body and file reference (or nil) for one transcript entry.
func (st *store) render(e *object) (string, string, *fileRef) {
	switch get(e, "kind") {
	case "message":
		who := "You"
		if get(e, "role") != "user" {
			who = title(pyStr(getOr(e, "role", "?")))
		}
		return who, pyStr(get(e, "content")), nil
	case "user-attachment":
		f := &fileRef{name: get(e, "file_name"), remote: get(e, "file_path"), bytes: get(e, "byteSize")}
		if truthy(get(e, "width")) {
			f.size = pyStr(get(e, "width")) + "x" + pyStr(get(e, "height"))
		}
		return "You", fmt.Sprintf("📎 attachment `%s` (%s)", pyStr(get(e, "file_name")), pyStr(getOr(e, "secondaryText", ""))), f
	case "send-message":
		m := asObject(get(e, "message"))
		switch get(m, "type") {
		case "text":
			return "Bot", pyStr(get(m, "content")), nil
		case "attachment":
			f := &fileRef{name: get(m, "file_name"), remote: get(m, "url")}
			return "Bot", fmt.Sprintf("📎 attachment `%s`", pyStr(get(m, "file_name"))), f
		case "widget":
			w := asObject(get(m, "widget"))
			var opts []string
			for _, o := range asList(getOr(w, "options", []any{})) {
				opts = append(opts, "  - "+pyStr(get(o, "label")))
			}
			return "Bot", fmt.Sprintf("🔘 **%s**\n%s", pyStr(get(w, "prompt")), strings.Join(opts, "\n")), nil
		case "cursor-agent":
			info := get(st.cloud, pyStr(get(m, "bcId")))
			pr := ""
			if truthy(get(info, "prUrl")) {
				pr = fmt.Sprintf(" — PR %s (%s)", pyStr(get(info, "prUrl")), pyStr(get(info, "prState")))
			}
			return "Bot", fmt.Sprintf("🤖 cloud agent: **%s** `%s`%s", pyStr(get(m, "title")), pyStr(get(m, "bcId")), pr), nil
		case "credential-request":
			c := asObject(get(m, "credentialRequest"))
			var sites []string
			for _, x := range asList(getOr(c, "entries", []any{})) {
				sites = append(sites, pyStr(getOr(asObject(x), "website", "")))
			}
			return "Bot", fmt.Sprintf("🔑 credential request (%s): %s — %s", pyStr(get(c, "kind")), pyStr(get(c, "goal")), strings.Join(sites, ", ")), nil
		case "secret-request":
			s := asObject(get(m, "secretRequest"))
			target := getOr(s, "target", &object{})
			return "Bot", fmt.Sprintf("🔐 secret request: **%s** → `%s` (value not stored locally)", pyStr(get(s, "label")), pyStr(get(target, "name"))), nil
		case "connector":
			return "Bot", fmt.Sprintf("🔌 connector `%s` (%s)", pyStr(get(m, "connector")), pyStr(get(m, "variant"))), nil
		}
		return "Bot", "```json\n" + pyJSON(m, false) + "\n```", nil
	case "event":
		ev := asObject(get(e, "event"))
		return "Event", fmt.Sprintf("⚙️ %s: %s **%s** (`%s`)", pyStr(get(ev, "type")), pyStr(get(ev, "action")),
			pyStr(getOr(ev, "automationName", "")), pyStr(getOr(ev, "automationId", ""))), nil
	case "voice-call":
		c := asObject(get(e, "call"))
		secs := pyFixed0(number(getOr(c, "durationMs", nil)) / 1000)
		return "Event", fmt.Sprintf("📞 voice call %ss, %s turns, ended: %s", secs, pyStr(get(c, "turnCount")), pyStr(get(c, "ending"))), nil
	case "mcp-app":
		args := pyStr(getOr(e, "toolArgumentsJson", ""))
		if raw, ok := getOr(e, "toolArgumentsJson", "").(string); ok {
			if v, err := decodeJSON(strings.NewReader(raw)); err == nil {
				args = pyJSON(v, false)
			}
		}
		return "Bot", fmt.Sprintf("🧩 MCP app **%s / %s**\n\n```json\n%s\n```", pyStr(get(e, "serverName")), pyStr(get(e, "toolName")), args), nil
	}
	return "?", "```json\n" + pyJSON(e, false) + "\n```", nil
}

func run(src, out string, now time.Time) error {
	storeDir := filepath.Join(src, "sand-client-persistence")
	st, err := loadStore(storeDir)
	if err != nil {
		return err
	}
	roster, err := st.slice("roster.last-roster")
	if err != nil {
		return err
	}
	cloudInfos, err := st.slice("cloud-agents.infos")
	if err != nil {
		return err
	}
	refs, err := st.slice("ui-agent-refs")
	if err != nil {
		return err
	}
	sidebar, err := st.slice("sidebar.last-sections")
	if err != nil {
		return err
	}
	st.cloud = &object{vals: map[string]any{}}
	for _, e := range asList(get(cloudInfos, "entries")) {
		st.cloud.set(pyStr(get(e, "bcId")), get(e, "info"))
	}
	rows := slices.Clone(asList(get(roster, "rows")))
	transcripts := st.byLastSegment(".transcript.replicas.")
	drafts := st.byLastSegment(".composer-drafts.")
	pins := get(refs, "pinnedAgentIds")
	sections := get(sidebar, "sections")

	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	type botSummary struct {
		name                     string
		entries, threads, nfiles int
	}
	var summary []botSummary
	used := map[string]bool{}
	sort.SliceStable(rows, func(i, j int) bool {
		return strings.ToLower(pyStr(get(rows[i], "name"))) < strings.ToLower(pyStr(get(rows[j], "name")))
	})
	rosterIDs := map[string]bool{}
	for _, rv := range rows {
		rosterIDs[pyStr(get(asObject(rv), "id"))] = true
	}
	for _, rv := range rows {
		r := asObject(rv)
		id := pyStr(get(r, "id"))
		rname := pyStr(get(r, "name"))
		name := safe(rname)
		if used[name] {
			name = fmt.Sprintf("%s (%s)", name, prefix(id, 8))
		}
		used[name] = true
		d := filepath.Join(out, name)
		for _, sub := range []string{"sessions", "raw"} {
			if err := os.MkdirAll(filepath.Join(d, sub), 0o755); err != nil {
				return err
			}
		}

		t, hasT := transcripts[id]
		var entries []*object
		if hasT && truthy(t) {
			for _, e := range asList(get(t, "entries")) {
				entries = append(entries, asObject(e))
			}
			sort.SliceStable(entries, func(i, j int) bool {
				a, b := entries[i], entries[j]
				if sa, sb := number(get(a, "seq")), number(get(b, "seq")); sa != sb {
					return sa < sb
				}
				return number(get(a, "timestampMs")) < number(get(b, "timestampMs"))
			})
		}

		var sb strings.Builder
		sec := "-"
		for _, s := range asList(sections) {
			if contains(getOr(s, "agentIds", []any{}), id) {
				sec = pyStr(get(s, "name"))
				break
			}
		}
		fmt.Fprintf(&sb, "# %s\n\n## System prompt / description\n\n", rname)
		desc := "_(empty)_"
		if truthy(get(r, "description")) {
			desc = pyStr(get(r, "description"))
		}
		sb.WriteString(desc + "\n\n")
		fmt.Fprintf(&sb, "> Only the bot description is cached locally. The full system prompt, memory and "+
			"automations live in the bot's remote store: `%s`.\n\n", pyStr(get(r, "path")))
		sb.WriteString("## Settings\n\n| Field | Value |\n|---|---|\n")
		for _, key := range []string{"id", "title", "avatarShape", "avatarColor", "voiceId", "voiceSpeed", "voiceLanguage",
			"harness", "origin", "visibility", "isGroup", "notificationsEnabled", "notifyOnUpdatesEnabled"} {
			fmt.Fprintf(&sb, "| %s | `%s` |\n", key, pyStr(get(r, key)))
		}
		fmt.Fprintf(&sb, "| createdAt | %s |\n| lastActivityAt | %s |\n", ts(get(r, "createdAt")), ts(get(r, "lastActivityAt")))
		fmt.Fprintf(&sb, "| pinned | %s |\n| sidebar section | %s |\n", pyStr(contains(pins, id)), sec)
		autos := &object{vals: map[string]any{}}
		for _, e := range entries {
			ev := get(e, "event")
			if get(e, "kind") == "event" && truthy(get(ev, "automationId")) {
				autos.set(pyStr(get(ev, "automationId")), get(ev, "automationName"))
			}
		}
		if len(autos.keys) > 0 {
			sb.WriteString("\n## Automations seen in transcript\n\n")
			for _, k := range autos.keys {
				fmt.Fprintf(&sb, "- %s (`%s`)\n", pyStr(autos.vals[k]), k)
			}
		}
		if draft, ok := drafts[id]; ok {
			sb.WriteString("\n## Unsent composer draft\n\n```json\n" + pyJSON(draft, false) + "\n```\n")
		}
		if err := os.WriteFile(filepath.Join(d, "system-prompt.md"), []byte(sb.String()), 0o644); err != nil {
			return err
		}

		// sessions/*.md grouped by thread id, in first-seen order
		var order []string
		threads := map[string][]*object{}
		for _, e := range entries {
			tid := threadOf(e)
			if tid == "" {
				tid = "misc"
			}
			if _, ok := threads[tid]; !ok {
				order = append(order, tid)
			}
			threads[tid] = append(threads[tid], e)
		}
		var files []*fileRef
		for _, tid := range order {
			es := threads[tid]
			first, last := number(get(es[0], "timestampMs")), number(get(es[0], "timestampMs"))
			for _, e := range es {
				first = min(first, number(get(e, "timestampMs")))
				last = max(last, number(get(e, "timestampMs")))
			}
			sb.Reset()
			fmt.Fprintf(&sb, "# %s — thread %s\n\n%d entries, %s → %s\n\n---\n\n", rname, tid, len(es), ts(first), ts(last))
			for _, e := range es {
				who, body, f := st.render(e)
				if f != nil {
					f.thread, f.time = tid, ts(get(e, "timestampMs"))
					files = append(files, f)
				}
				fmt.Fprintf(&sb, "### %s · %s · `%s`\n\n%s\n\n", who, ts(get(e, "timestampMs")), pyStr(get(e, "id")), body)
			}
			fn := prefix(ts(first), 10) + "_thread-" + tid + ".md"
			if err := os.WriteFile(filepath.Join(d, "sessions", fn), []byte(sb.String()), 0o644); err != nil {
				return err
			}
		}

		// files.md manifest (attachments are stored on the remote box; only references exist locally)
		sb.Reset()
		fmt.Fprintf(&sb, "# %s — files\n\n", rname)
		if len(files) == 0 {
			sb.WriteString("_No attachments in the local transcript cache._\n")
		} else {
			sb.WriteString("Attachments live on the bot's remote box; paths below are references, not local copies.\n\n" +
				"| Time | Thread | File | Size | Remote path |\n|---|---|---|---|---|\n")
			for _, x := range files {
				fmt.Fprintf(&sb, "| %s | %s | %s | %s %s | `%s` |\n", x.time, x.thread, pyStr(x.name), orEmpty(x.bytes), orEmpty(x.size), pyStr(x.remote))
			}
		}
		if err := os.WriteFile(filepath.Join(d, "files.md"), []byte(sb.String()), 0o644); err != nil {
			return err
		}

		if err := os.WriteFile(filepath.Join(d, "raw", "bot.json"), []byte(pyJSON(r, false)), 0o644); err != nil {
			return err
		}
		if hasT && truthy(t) {
			if err := os.WriteFile(filepath.Join(d, "raw", "transcript.json"), []byte(pyJSON(t, false)), 0o644); err != nil {
				return err
			}
		}
		summary = append(summary, botSummary{name, len(entries), len(order), len(files)})
	}

	// Transcripts the roster no longer lists (bot deleted, or created offline) would otherwise be dropped.
	var orphans []string
	for _, id := range st.keysOf("transcript.replicas.") {
		if !rosterIDs[id] {
			orphans = append(orphans, id)
		}
	}
	sort.Slice(orphans, func(i, j int) bool { return orphans[i] < orphans[j] })
	for _, id := range orphans {
		t, _ := st.slice("transcript.replicas." + id)
		var entries []*object
		for _, e := range asList(get(t, "entries")) {
			entries = append(entries, asObject(e))
		}
		if len(entries) == 0 {
			continue
		}
		sort.SliceStable(entries, func(i, j int) bool {
			return number(get(entries[i], "timestampMs")) < number(get(entries[j], "timestampMs"))
		})
		d := filepath.Join(out, "_orphans", id)
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "# Unlisted bot %s\n\n%d entries, %s → %s\n\n"+
			"The roster does not list this id, so its name and settings are unknown. "+
			"The transcript below is kept so the session survives.\n\n---\n\n",
			id, len(entries), ts(get(entries[0], "timestampMs")), ts(get(entries[len(entries)-1], "timestampMs")))
		for _, e := range entries {
			who, body, _ := st.render(e)
			fmt.Fprintf(&sb, "### %s · %s · `%s`\n\n%s\n\n", who, ts(get(e, "timestampMs")), pyStr(get(e, "id")), body)
		}
		if err := os.WriteFile(filepath.Join(d, "transcript.md"), []byte(sb.String()), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(d, "transcript.json"), []byte(pyJSON(t, false)), 0o644); err != nil {
			return err
		}
		fmt.Printf("unlisted bot %s\t%d entries\n", id, len(entries))
	}

	// shared data + full raw copy of the store
	shared := filepath.Join(out, "_shared")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(shared, "cloud-agents.json"), []byte(pyJSON(st.cloud, false)), 0o644); err != nil {
		return err
	}
	side := &object{vals: map[string]any{}}
	side.set("sections", sections)
	side.set("pinnedAgentIds", pins)
	if err := os.WriteFile(filepath.Join(shared, "sidebar.json"), []byte(pyJSON(side, true)), 0o644); err != nil {
		return err
	}
	if err := copyTree(filepath.Join(src, "attachment-image-cache"), filepath.Join(shared, "attachment-image-cache")); err != nil {
		return err
	}
	if err := copyTree(storeDir, filepath.Join(shared, "raw-sand-client-persistence")); err != nil {
		return err
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "# Grok Bot backup — %s\n\nSource: `%s`\n\n| Bot | Entries | Sessions | Files |\n|---|---|---|---|\n",
		now.Format("2006-01-02 15:04"), src)
	for _, s := range summary {
		fmt.Fprintf(&sb, "| [%s](<%s/system-prompt.md>) | %d | %d | %d |\n", s.name, s.name, s.entries, s.threads, s.nfiles)
	}
	sb.WriteString("\nTranscripts are the app's local cache, not the full history: the store keeps a rolling window " +
		"(45, 125 or 200 entries per bot, oldest sessions dropped first) and the rest, with the system prompts " +
		"and attachment files, lives on the server. Take a fresh snapshot regularly; a later snapshot can hold " +
		"less than an earlier one.\n")
	if len(orphans) > 0 {
		fmt.Fprintf(&sb, "\nThe roster no longer lists %d bot id(s) that still have a local transcript, "+
			"under `_orphans/`:\n\n", len(orphans))
		for _, id := range orphans {
			fmt.Fprintf(&sb, "- `%s`\n", id)
		}
	}
	if err := os.WriteFile(filepath.Join(out, "README.md"), []byte(sb.String()), 0o644); err != nil {
		return err
	}
	for _, s := range summary {
		fmt.Printf("%s\t%d\t%d\t%d\n", s.name, s.entries, s.threads, s.nfiles)
	}
	return nil
}

func prefix(s string, n int) string {
	r := []rune(s)
	return string(r[:min(n, len(r))])
}

func contains(list any, id string) bool {
	return slices.ContainsFunc(asList(list), func(v any) bool { return v == id })
}

// orEmpty mirrors Python's `x or ”` inside an f-string.
func orEmpty(v any) string {
	if !truthy(v) {
		return ""
	}
	return pyStr(v)
}

// copyTree copies src into dst, merging into existing directories and keeping file modes and mtimes.
// A src that does not exist is not an error: the app drops cache directories it no longer uses.
func copyTree(src, dst string) error {
	if _, err := os.Stat(src); os.IsNotExist(err) {
		return nil
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := os.Stat(p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, b, info.Mode().Perm()); err != nil {
			return err
		}
		return os.Chtimes(target, info.ModTime(), info.ModTime())
	})
}
