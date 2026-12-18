package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// SaveDialog asks where to save a file, starting from name. It returns ""
// when the user cancels.
type SaveDialog func(name string) (string, error)

// SetSaveDialog supplies the native save dialog (spec 116). It's a function,
// not a method, so Wails doesn't bind it for the frontend.
func SetSaveDialog(s *Service, d SaveDialog) { s.saveDialog = d }

// SaveTextFile saves a Markdown file from the chat where the user picks
// (spec 116). The name comes from the agent, so only its base is offered and
// it always ends in .md or .markdown. It returns the path written, or ""
// when the dialog was cancelled.
func (s *Service) SaveTextFile(name, text string) (string, error) {
	if s.saveDialog == nil {
		return "", errors.New("saving files isn't available")
	}
	p, err := s.saveDialog(markdownName(name))
	if err != nil || p == "" {
		return "", err
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		return "", err
	}
	return p, nil
}

func markdownName(name string) string {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if base == "." || base == "/" || base == ".." {
		base = "file"
	}
	if l := strings.ToLower(base); !strings.HasSuffix(l, ".md") && !strings.HasSuffix(l, ".markdown") {
		base += ".md"
	}
	return base
}
