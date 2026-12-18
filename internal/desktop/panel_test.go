package desktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/watch"
)

type panelAPI struct {
	API
	awake map[string]bool
	calls []string
}

var course = kagent.Ref{Namespace: "kagent", Name: "substrate-course"}

func (p *panelAPI) Schedules(context.Context) ([]kagent.Schedule, error) {
	t0 := time.Date(2026, 11, 15, 10, 0, 0, 0, time.UTC)
	return []kagent.Schedule{
		{ID: "s1", Agent: course, Name: "Nightly research", Cron: "15 22 * * *", Paused: true},
		{ID: "s2", Agent: course, Name: "LinkedIn draft", Cron: "0 11 * * 1-5", NextRun: t0, Prompt: "Draft a post."},
		{ID: "s3", Agent: kagent.Ref{Namespace: "kagent", Name: "other"}, Name: "Not mine", Cron: "0 9 * * *"},
	}, nil
}

func (p *panelAPI) Executions(_ context.Context, id string, _ int) ([]kagent.Execution, error) {
	if id == "s2" {
		return []kagent.Execution{
			{SessionID: "r1", State: "SUCCEEDED", CreatedAt: time.Unix(100, 0)},
			{SessionID: "r2", State: "FAILED", CreatedAt: time.Unix(200, 0), Failure: "timeout"},
		}, nil
	}
	return nil, nil
}

func (p *panelAPI) SessionInfo(_ context.Context, id string) (kagent.SessionInfo, error) {
	info := kagent.SessionInfo{ID: id, State: "SUSPENDED", Actor: "session-" + id}
	if p.awake[id] {
		info.State = "READY"
	}
	return info, nil
}

func (p *panelAPI) Checkpoints(_ context.Context, id string) ([]kagent.Checkpoint, error) {
	if id == "c2" {
		return []kagent.Checkpoint{{ID: "cp1", State: "READY"}}, nil
	}
	return nil, nil
}

func (p *panelAPI) CreateCheckpoint(_ context.Context, agent kagent.Ref, sessionID, _ string) (kagent.Checkpoint, error) {
	p.calls = append(p.calls, "checkpoint "+agent.Name+" "+sessionID)
	return kagent.Checkpoint{ID: "cp2", State: "CREATING"}, nil
}

func (p *panelAPI) WaitCheckpoint(_ context.Context, id string) (kagent.Checkpoint, error) {
	p.calls = append(p.calls, "wait "+id)
	return kagent.Checkpoint{ID: id, State: "READY"}, nil
}

func (p *panelAPI) ForkSession(_ context.Context, checkpointID, _ string) (string, error) {
	p.calls = append(p.calls, "fork "+checkpointID)
	return "c9", nil
}

func (p *panelAPI) RenameSession(_ context.Context, id, name string) error {
	p.calls = append(p.calls, "rename "+id+" "+name)
	return nil
}

func (p *panelAPI) Sessions(context.Context, kagent.Ref) ([]kagent.Session, error) {
	return []kagent.Session{{ID: "c1", Name: "Course sync", UpdatedAt: time.Unix(500, 0)}}, nil
}

func (p *panelAPI) History(context.Context, kagent.Ref, string) ([]chat.Message, error) {
	return []chat.Message{
		{Role: chat.RoleUser, Text: "watch https://www.youtube.com/watch?v=abc."},
		{Role: chat.RoleTool, Tool: &chat.Tool{Name: "Write", Args: `{"file_path": "/data/course/016-microvm.uk.md"}`}},
		{Role: chat.RoleTool, Tool: &chat.Tool{CallID: "s1", Name: "get_desktop_state", Images: []chat.Image{{MediaType: "image/jpeg", Data: "QUJD"}}}},
		{Role: chat.RoleTool, Tool: &chat.Tool{CallID: "s2", Name: "get_desktop_state", Images: []chat.Image{{MediaType: "image/jpeg", Data: "REVG"}}}},
		{Role: chat.RoleAgent, Text: "Saved `/data/course/CAPTIONS.md` and the chart https://cdn.example.com/a.png", Files: []chat.File{{Name: "slides.pdf", MediaType: "application/pdf", URL: "https://x/slides.pdf"}, {Name: "evil.app", URL: "file:///Applications/evil.app"}}},
	}, nil
}

func TestAgentPanel(t *testing.T) {
	svc := New(&panelAPI{awake: map[string]bool{}}, "", watch.New(nil, nil), func(string, any) {})
	p, err := svc.AgentPanel(course.Namespace, course.Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Upcoming) != 2 || p.Upcoming[0].Name != "LinkedIn draft" || p.Upcoming[0].When != "Weekdays at 11:00" || !p.Upcoming[1].Paused {
		t.Fatalf("upcoming = %+v", p.Upcoming)
	}
	if p.Upcoming[0].Cron != "0 11 * * 1-5" || p.Upcoming[0].Prompt != "Draft a post." {
		t.Fatalf("expanded row data = %q, %q", p.Upcoming[0].Cron, p.Upcoming[0].Prompt)
	}
	if len(p.Runs) != 2 || p.Runs[0].SessionID != "r2" || p.Runs[0].Schedule != "LinkedIn draft" || p.Runs[0].Failure != "timeout" {
		t.Fatalf("runs = %+v", p.Runs)
	}
}

func TestSessionComputer(t *testing.T) {
	api := &panelAPI{awake: map[string]bool{"c2": true}}
	svc := New(api, "", watch.New(nil, nil), func(string, any) {})
	if c, _ := svc.SessionComputer("c1"); c.State != "SUSPENDED" {
		t.Fatalf("c1 = %+v", c)
	}
	if c, _ := svc.SessionComputer("c2"); c.State != "READY" || c.Actor != "session-c2" || len(c.Checkpoints) != 1 {
		t.Fatalf("c2 = %+v", c)
	}
}

func TestCloneSessionCheckpointsForksAndNames(t *testing.T) {
	api := &panelAPI{awake: map[string]bool{}}
	svc := New(api, "", watch.New(nil, nil), func(string, any) {})
	id, err := svc.CloneSession(course.Namespace, course.Name, "c1", "Course sync")
	if err != nil || id != "c9" {
		t.Fatalf("clone = %q, %v", id, err)
	}
	want := "checkpoint substrate-course c1,wait cp2,fork cp2,rename c9 Course sync (clone)"
	if got := strings.Join(api.calls, ","); got != want {
		t.Fatalf("calls = %s", got)
	}
}

func TestLibraryCollectsLinksAndFiles(t *testing.T) {
	svc := New(&panelAPI{awake: map[string]bool{}}, "", watch.New(nil, nil), func(string, any) {})
	items, err := svc.Library(course.Namespace, course.Name)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]LibraryItem{}
	for _, it := range items {
		got[it.Kind+":"+it.Name] = it
		if it.SessionID != "c1" || it.Chat != "Course sync" {
			t.Errorf("item without its chat: %+v", it)
		}
	}
	for _, want := range []string{
		"link:www.youtube.com/watch?v=abc", // trailing "." trimmed
		"file:016-microvm.uk.md",           // written with the Write tool
		"file:CAPTIONS.md",                 // workspace path in a reply
		"media:cdn.example.com/a.png",      // image link
		"file:slides.pdf",                  // file part
	} {
		if _, ok := got[want]; !ok {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	shots := 0
	for _, it := range items {
		if it.Image != "" {
			shots++
			if it.Kind != "media" || !strings.HasPrefix(it.Image, "data:image/jpeg;base64,") {
				t.Errorf("screenshot item = %+v", it)
			}
		}
	}
	if shots != 2 {
		t.Errorf("screenshots = %d, want 2 (same tool name, different calls)", shots)
	}
	if got["file:slides.pdf"].URL != "https://x/slides.pdf" || got["file:evil.app"].URL != "" {
		t.Errorf("file part URLs: only http(s) kept: %+v %+v", got["file:slides.pdf"], got["file:evil.app"])
	}
	if w := got["file:016-microvm.uk.md"]; w.Path != "/data/course/016-microvm.uk.md" || w.Via != "Write" {
		t.Errorf("written file = %+v", w)
	}
}
