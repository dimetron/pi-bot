package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSync(t *testing.T) {
	root := t.TempDir()
	var calls []string
	git := func(args ...string) error { calls = append(calls, strings.Join(args, " ")); return nil }

	if err := sync(repo{"u", "a/b", "v1"}, root, git); err != nil {
		t.Fatal(err)
	}
	if want := "-c advice.detachedHead=false clone --quiet --depth 1 --branch v1 u " + filepath.Join(root, "a/b"); calls[0] != want {
		t.Fatalf("clone = %q", calls[0])
	}

	os.MkdirAll(filepath.Join(root, "a/b/.git"), 0o755)
	os.MkdirAll(filepath.Join(root, "c/.git"), 0o755)
	calls = nil
	sync(repo{"u", "a/b", "v1"}, root, git) // tag clone: kept
	sync(repo{"u", "c", ""}, root, git)     // branch clone: pulled
	if len(calls) != 1 || calls[0] != "-C "+filepath.Join(root, "c")+" pull --ff-only --quiet" {
		t.Fatalf("calls = %q", calls)
	}
}
