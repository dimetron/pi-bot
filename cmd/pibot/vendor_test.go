package main

import (
	"strings"
	"testing"
)

// The terminal (spec 118) imports init, Terminal and FitAddon from the
// vendored ghostty-web bundle, whose wasm is inlined as a data URL. If an
// upgrade changes either, frontend/vendor/README.md and terminal.js need a look.
func TestVendoredGhosttyWeb(t *testing.T) {
	b, err := frontend.ReadFile("frontend/vendor/ghostty-web.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	if !strings.Contains(js, "data:application/wasm;base64,") {
		t.Error("ghostty-web no longer inlines its wasm")
	}
	tail := js[strings.LastIndex(js, "export {"):]
	for _, name := range []string{"init", "Terminal", "FitAddon"} {
		if !strings.Contains(tail, " as "+name+",") && !strings.Contains(tail, " as "+name+"\n") {
			t.Errorf("bundle does not export %s, which terminal.js imports", name)
		}
	}
	lic, err := frontend.ReadFile("frontend/vendor/ghostty-web.LICENSE")
	if err != nil || !strings.Contains(string(lic), "MIT License") {
		t.Errorf("ghostty-web.LICENSE missing or not MIT: %v", err)
	}
}
