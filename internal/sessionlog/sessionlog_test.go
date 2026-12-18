package sessionlog

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dimetron/pi-bot/internal/chat"
)

func lines(t *testing.T, path string) []Record {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []Record
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var r Record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, r)
	}
	return out
}

func TestAppendWritesMetaOnceAndLines(t *testing.T) {
	root := t.TempDir()
	l := New(root)
	l.Append("s1", "kagent/pi-go", Record{MessageID: "m1", Type: TypeSend, Text: "hi"})
	l.Append("s1", "kagent/other", Record{MessageID: "m1", Type: TypeEvent, Event: &chat.Event{Kind: chat.EventCompleted}})

	var m Meta
	b, err := os.ReadFile(filepath.Join(root, "s1", "meta.json"))
	if err != nil || json.Unmarshal(b, &m) != nil {
		t.Fatalf("meta: %v %s", err, b)
	}
	if m.SessionID != "s1" || m.Agent != "kagent/pi-go" || m.Created.IsZero() {
		t.Fatalf("meta = %+v", m)
	}
	recs := lines(t, filepath.Join(root, "s1", "events.jsonl"))
	if len(recs) != 2 || recs[0].Text != "hi" || recs[1].Event.Kind != chat.EventCompleted || recs[0].Time.IsZero() {
		t.Fatalf("records = %+v", recs)
	}
}

func TestPermissions(t *testing.T) {
	root := t.TempDir()
	New(root).Append("s1", "a", Record{Type: TypeStop})
	for path, want := range map[string]os.FileMode{
		filepath.Join(root, "s1"):                 0o700,
		filepath.Join(root, "s1", "meta.json"):    0o600,
		filepath.Join(root, "s1", "events.jsonl"): 0o600,
	} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s = %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
}

func TestUnsafeSessionIDWritesNothing(t *testing.T) {
	root := t.TempDir()
	l := New(root)
	for _, id := range []string{"", ".", "..", "../x", "a/b", `a\b`} {
		l.Append(id, "a", Record{Type: TypeSend})
	}
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Fatalf("wrote %v", ents)
	}
	if filepath.Dir(root) != "" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(root), "x")); err == nil {
			t.Fatal("escaped the root")
		}
	}
}

func TestImageDataIsReplacedBySize(t *testing.T) {
	root := t.TempDir()
	ev := &chat.Event{Kind: chat.EventTool, Tool: &chat.Tool{CallID: "c", Images: []chat.Image{{MediaType: "image/png", Data: strings.Repeat("A", 1000)}}}}
	New(root).Append("s1", "a", Record{Type: TypeEvent, Event: ev})
	recs := lines(t, filepath.Join(root, "s1", "events.jsonl"))
	if got := recs[0].Event.Tool.Images[0]; got.Data != "<1000 bytes>" || got.MediaType != "image/png" {
		t.Fatalf("image = %+v", got)
	}
	if len(ev.Tool.Images[0].Data) != 1000 {
		t.Fatal("redact changed the caller's event")
	}
}

func TestConcurrentAppendsGiveWholeLines(t *testing.T) {
	root := t.TempDir()
	l := New(root)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.Append("s1", "a", Record{Type: TypeSend, Text: strings.Repeat("x", 5000)})
		}()
	}
	wg.Wait()
	if n := len(lines(t, filepath.Join(root, "s1", "events.jsonl"))); n != 50 {
		t.Fatalf("lines = %d", n)
	}
}

func TestNilAndEmptyRootLogNothing(t *testing.T) {
	var l *Log
	l.Append("s1", "a", Record{Type: TypeSend})
	if New("") != nil {
		t.Fatal("empty root should give a nil log")
	}
}

func TestRootHonoursEnv(t *testing.T) {
	t.Setenv("PIBOT_SESSIONS_DIR", "/x/y")
	if Root() != "/x/y" {
		t.Fatal(Root())
	}
	t.Setenv("PIBOT_SESSIONS_DIR", "")
	t.Setenv("HOME", "/home/u")
	if Root() != filepath.Join("/home/u", ".pi-bot", "agent", "sessions") {
		t.Fatal(Root())
	}
}
