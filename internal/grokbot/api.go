package grokbot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// Agent is one Grok Bot, as ListGrokBotAgents returns it.
type Agent struct {
	ID          string  `json:"id"`
	AgentID     string  `json:"agentId"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Title       string  `json:"title"`
	Harness     string  `json:"harness"`
	AvatarShape string  `json:"avatarShape"`
	AvatarColor string  `json:"avatarColor"`
	VoiceID     string  `json:"voiceId"`
	VoiceSpeed  float64 `json:"voiceSpeed"`
	VoiceLang   string  `json:"voiceLanguage"`
	Origin      string  `json:"origin"`
	Visibility  string  `json:"visibility"`
	CreatedAtMs int64   `json:"createdAtMs,string"`
	UpdatedAtMs int64   `json:"updatedAtMs,string"`
	IsGroup     bool    `json:"isGroup"`
	PublicDesc  string  `json:"publicDescription"`
	Purpose     string  `json:"purpose"`
}

// UUID is the identifier the per-agent endpoints take. ListGrokBotAgents
// returns a numeric legacy id in "id" and the UUID in "agentId".
func (a Agent) UUID() string {
	if a.AgentID != "" {
		return a.AgentID
	}
	return a.ID
}

// Agents lists every bot on the account.
func (c *Client) Agents(ctx context.Context) ([]Agent, error) {
	var out struct {
		Agents    []Agent `json:"agents"`
		Truncated bool    `json:"truncated"`
	}
	if err := c.call(ctx, "ListGrokBotAgents", nil, &out); err != nil {
		return nil, err
	}
	if out.Truncated {
		return out.Agents, fmt.Errorf("ListGrokBotAgents: response truncated at %d agents", len(out.Agents))
	}
	return out.Agents, nil
}

// Trigger is the parsed scheduling rule of a Routine.
type Trigger struct {
	Type     string `json:"type"`
	Schedule string `json:"schedule"`
	FiresAt  string `json:"firesAt"`
}

// Routine is one scheduled run. RecordJSON carries the full prompt.
type Routine struct {
	AutomationID        string `json:"automationId"`
	RoutineID           string `json:"routineId"`
	Name                string `json:"name"`
	TriggerDescription  string `json:"triggerDescription"`
	TriggerPresentation string `json:"triggerPresentationJson"`
	Schedule            string `json:"schedule"`
	IsEnabled           bool   `json:"isEnabled"`
	NextRunAtMs         int64  `json:"nextRunAtMs,string"`
	CreatedAtMs         int64  `json:"createdAtMs,string"`
	RunAsDisplayName    string `json:"runAsDisplayName"`

	RecordJSON string `json:"recordJson"`
}

// Record is the routine's own record: id, name, prompt, trigger.
type Record struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Prompt  string  `json:"prompt"`
	Trigger Trigger `json:"trigger"`
	Enabled bool    `json:"isEnabled"`
}

// ParsedRecord decodes RecordJSON, which is where the prompt lives. The
// routine list itself carries no prompt field.
func (r Routine) ParsedRecord() (Record, error) {
	var rec Record
	if r.RecordJSON == "" {
		return rec, fmt.Errorf("routine %s has no recordJson", r.RoutineID)
	}
	if err := json.Unmarshal([]byte(r.RecordJSON), &rec); err != nil {
		return rec, fmt.Errorf("routine %s: %w", r.RoutineID, err)
	}
	return rec, nil
}

// Routines lists one bot's scheduled runs.
func (c *Client) Routines(ctx context.Context, agentUUID, timeZone string) ([]Routine, error) {
	in := map[string]string{"agentId": agentUUID}
	if timeZone != "" {
		in["timeZone"] = timeZone
	}
	var out struct {
		Routines []Routine `json:"routines"`
	}
	if err := c.call(ctx, "ListGrokBotAgentRoutines", in, &out); err != nil {
		return nil, err
	}
	return out.Routines, nil
}

// Entry is one transcript entry. Body is base64 JSON in the wire format; use
// DecodedBody to read it.
type Entry struct {
	Seq         int64  `json:"seq,string"`
	EntryKind   string `json:"entryKind"`
	Body        string `json:"body"`
	BlobHash    string `json:"blobHash"`
	UpdatedSeq  int64  `json:"updatedSeq,string"`
	EntryID     string `json:"entryId"`
	BodyOmitted bool   `json:"bodyOmitted"`
}

// TranscriptEntry is the decoded JSON inside Entry.Body.
type TranscriptEntry struct {
	Kind        string          `json:"kind"`
	ID          string          `json:"id"`
	Role        string          `json:"role"`
	Content     string          `json:"content"`
	TimestampMs float64         `json:"timestampMs"`
	Raw         json.RawMessage `json:"-"`
}

// DecodedBody unmarshals the base64 body.
func (e Entry) DecodedBody() (TranscriptEntry, error) {
	var t TranscriptEntry
	raw, err := base64.StdEncoding.DecodeString(e.Body)
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(raw, &t); err != nil {
		return t, err
	}
	t.Raw = raw
	return t, nil
}

// TranscriptPage is one page of history, newest first.
type TranscriptPage struct {
	Entries    []Entry
	Generation int64
}

// Transcripts reads one page of a bot's history. beforeSeq pages backwards:
// pass the Seq from the previous page. Zero starts at the newest entry.
// limit is capped by the server, which pages at 100.
func (c *Client) Transcripts(ctx context.Context, agentUUID string, beforeSeq int64, limit int) (TranscriptPage, error) {
	in := map[string]any{"agentId": agentUUID, "limit": limit}
	if beforeSeq > 0 {
		in["beforeSeq"] = beforeSeq
	}
	var out struct {
		Entries    []Entry `json:"entries"`
		Generation int64   `json:"generation,string"`
	}
	if err := c.call(ctx, "ListGrokBotTranscriptEntries", in, &out); err != nil {
		return TranscriptPage{}, err
	}
	return TranscriptPage{Entries: out.Entries, Generation: out.Generation}, nil
}

// AllTranscripts pages back through a bot's whole history, oldest page last.
// It stops on a short page, a repeated cursor, or when ctx is done.
func (c *Client) AllTranscripts(ctx context.Context, agentUUID string, pageSize int) ([]Entry, error) {
	if pageSize <= 0 {
		pageSize = 100
	}
	var all []Entry
	var before int64
	for page := 0; ; page++ {
		if err := ctx.Err(); err != nil {
			return all, err
		}
		p, err := c.Transcripts(ctx, agentUUID, before, pageSize)
		if err != nil {
			return all, err
		}
		if len(p.Entries) == 0 {
			return all, nil
		}
		all = append(all, p.Entries...)

		oldest := p.Entries[0].Seq
		for _, e := range p.Entries[1:] {
			if e.Seq < oldest {
				oldest = e.Seq
			}
		}
		if len(p.Entries) < pageSize || oldest == 0 || oldest == before {
			return all, nil
		}
		before = oldest
	}
}

// Skill is one skill attached to a bot or a user.
type Skill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	Content     string `json:"content"`
}

func (c *Client) skills(ctx context.Context, method, agentUUID string) ([]Skill, error) {
	in := map[string]any{}
	if agentUUID != "" {
		in["agentId"] = agentUUID
	}
	var out struct {
		Skills []Skill `json:"skills"`
	}
	if err := c.call(ctx, method, in, &out); err != nil {
		return nil, err
	}
	return out.Skills, nil
}

// AgentSkills lists the skills attached to one bot.
func (c *Client) AgentSkills(ctx context.Context, agentUUID string) ([]Skill, error) {
	return c.skills(ctx, "ListGrokBotAgentSkills", agentUUID)
}

// UserSkills lists every skill on the account.
func (c *Client) UserSkills(ctx context.Context) ([]Skill, error) {
	return c.skills(ctx, "ListGrokBotUserSkills", "")
}

// File is an attachment the bot has stored.
type File struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	ByteSize   int64  `json:"byteSize,string"`
	MimeType   string `json:"mimeType"`
	ModifiedMs int64  `json:"modifiedAtMs,string"`
}

// AgentFiles lists one bot's stored files.
func (c *Client) AgentFiles(ctx context.Context, agentUUID string) ([]File, error) {
	var out struct {
		Files []File `json:"files"`
	}
	if err := c.call(ctx, "ListGrokBotAgentFiles", map[string]any{"agentId": agentUUID}, &out); err != nil {
		return nil, err
	}
	return out.Files, nil
}

// Todo is one item in a bot's task list.
type Todo struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

// Todos lists one bot's to-dos.
func (c *Client) Todos(ctx context.Context, agentUUID string) ([]Todo, error) {
	var out struct {
		Todos []Todo `json:"todos"`
	}
	if err := c.call(ctx, "ListGrokBotAgentTodos", map[string]any{"agentId": agentUUID}, &out); err != nil {
		return nil, err
	}
	return out.Todos, nil
}

// Memory is one remembered fact. Memories are per bot, not per account.
type Memory struct {
	FactID string `json:"factId"`
	Text   string `json:"text"`
}

// Memories lists one bot's remembered facts.
func (c *Client) Memories(ctx context.Context, agentUUID string) ([]Memory, error) {
	var out struct {
		Memories []Memory `json:"memories"`
	}
	if err := c.call(ctx, "ListGrokBotUserBotMemories", map[string]any{"agentId": agentUUID}, &out); err != nil {
		return nil, err
	}
	return out.Memories, nil
}

// Automation is a routine's underlying automation record.
type Automation struct {
	AutomationID string `json:"automationId"`
	RecordJSON   string `json:"recordJson"`
}

// Automations lists a bot's automation records.
func (c *Client) Automations(ctx context.Context, agentUUID string) ([]Automation, error) {
	var out struct {
		Automations []Automation `json:"automations"`
	}
	if err := c.call(ctx, "ListGrokBotAgentAutomations", map[string]any{"agentId": agentUUID}, &out); err != nil {
		return nil, err
	}
	return out.Automations, nil
}

// ExportPolicy reports whether the account allows export, and whether it is
// part of a team. "none" means the data must not leave the app.
func (c *Client) ExportPolicy(ctx context.Context, agentUUID string) (string, error) {
	var out struct {
		ExportPolicy string `json:"exportPolicy"`
		HasTeam      bool   `json:"hasTeam"`
	}
	if err := c.call(ctx, "GetGrokBotTemplateExportPolicy", map[string]any{"agentId": agentUUID}, &out); err != nil {
		return "", err
	}
	return out.ExportPolicy, nil
}

// Now is used for the record's timestamps; kept here so callers share one clock.
func Now() time.Time { return time.Now() }
