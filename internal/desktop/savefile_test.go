package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveTextFile(t *testing.T) {
	dir := t.TempDir()
	s := &Service{}
	var offered string
	SetSaveDialog(s, func(name string) (string, error) {
		offered = name
		return filepath.Join(dir, name), nil
	})
	p, err := s.SaveTextFile("/data/reports/notes.md", "# Hi\n")
	if err != nil || p != filepath.Join(dir, "notes.md") {
		t.Fatalf("got %q, %v", p, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "# Hi\n" {
		t.Fatalf("content %q", b)
	}
	if offered != "notes.md" {
		t.Fatalf("offered %q", offered)
	}
}

func TestSaveTextFileCancelled(t *testing.T) {
	s := &Service{}
	SetSaveDialog(s, func(string) (string, error) { return "", nil })
	if p, err := s.SaveTextFile("a.md", "x"); p != "" || err != nil {
		t.Fatalf("got %q, %v", p, err)
	}
	if _, err := (&Service{}).SaveTextFile("a.md", "x"); err == nil {
		t.Fatal("no dialog: want an error")
	}
}

func TestMarkdownName(t *testing.T) {
	for in, want := range map[string]string{
		"../../x": "x.md", "a/b/README.markdown": "README.markdown", "Notes.MD": "Notes.MD",
		`C:\tmp\plan.md`: "plan.md", "": "file.md", "..": "file.md", "report.txt": "report.txt.md",
	} {
		if got := markdownName(in); got != want {
			t.Errorf("markdownName(%q) = %q, want %q", in, got, want)
		}
	}
}
