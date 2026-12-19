package main

import (
	"strings"
	"testing"
)

// The pause card's Send is the only way to answer several tool calls or
// several questions (spec 109); one call or one question submits on the pick.
// The button once had no click handler, so such a pause could not be answered.
func TestPauseSendIsWired(t *testing.T) {
	b, err := frontend.ReadFile("frontend/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `send.addEventListener("click", () => submit())`) {
		t.Error("pause card: the Send button has no click handler")
	}
}
