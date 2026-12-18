package desktop

import (
	"regexp"
	"strings"
)

// Streaming RCA (2026-11-14, `pibot-probe -ask chief-of-staff -trace`): a reply
// arrives as ~25 appends 30-100 ms apart, then the same full snapshot twice
// (artifact-update with append=false, then the final Task). Re-rendering the
// whole Markdown on each of them made the bubble flicker for two reasons:
// the UI replaced the bubble's DOM every time (fixed in app.js), and
// half-written Markdown parses into a different block structure than the
// finished text. The worst case is a trailing marker-only line: "text\n-"
// is a setext <h2> for one frame before it becomes "text\n- item", a list.

// markerLine matches a last line that holds only block markers so far:
// "-", "==", "#", ">", "|--", "1.", a run of backticks, and so on.
var markerLine = regexp.MustCompile("^\\s*(?:[-=*_+#>|:`~]+|\\d+[.)]?)\\s*$")

// stabilize returns the part of an unfinished reply that renders the same way
// once more text arrives. It drops a trailing line that holds only markers.
// Use it for live updates only; the finished reply is rendered as is.
func stabilize(text string) string {
	i := strings.LastIndexByte(text, '\n')
	last := text[i+1:]
	if strings.TrimSpace(last) != "" && markerLine.MatchString(last) {
		return text[:i+1]
	}
	return text
}

// partStream accumulates the text of each reply part and decides when an
// update is worth sending to the UI.
type partStream struct {
	text map[string]string // full text so far, per part
	sent map[string]string // text last rendered to the UI, per part
	keys []string          // parts in arrival order
}

func newPartStream() *partStream {
	return &partStream{text: map[string]string{}, sent: map[string]string{}}
}

// add applies a delta and returns the text to render, or ok=false when the
// UI already shows exactly that (duplicate snapshots, held-back markers).
func (p *partStream) add(part, text string, appendText bool) (string, bool) {
	if _, seen := p.text[part]; !seen {
		p.keys = append(p.keys, part)
	}
	if appendText {
		p.text[part] += text
	} else {
		p.text[part] = text
	}
	return p.render(part, stabilize(p.text[part]))
}

// finish returns, per part, the full text wherever the UI still shows a
// stabilized prefix, so the finished reply is exact.
func (p *partStream) finish() map[string]string {
	out := map[string]string{}
	for _, k := range p.keys {
		if s, ok := p.render(k, p.text[k]); ok {
			out[k] = s
		}
	}
	return out
}

func (p *partStream) render(part, s string) (string, bool) {
	if prev, ok := p.sent[part]; ok && prev == s {
		return "", false
	}
	p.sent[part] = s
	return s, true
}
