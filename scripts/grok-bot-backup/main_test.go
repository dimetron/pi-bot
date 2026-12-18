package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeKey(t *testing.T) {
	// "a.b" in lower-case base32 without padding, as the store names its blobs.
	got, err := decodeKey("mexge.blob")
	if err != nil || got != "a.b" {
		t.Fatalf("decodeKey = %q, %v", got, err)
	}
}

func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		`a/b:c`:      "a_b_c",
		" .x. ":      "x",
		"...":        "unnamed",
		"AGW GH · x": "AGW GH · x",
	} {
		if got := safe(in); got != want {
			t.Errorf("safe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestThreadOf(t *testing.T) {
	for id, want := range map[string]string{"t12-3": "12", "tb-1": "b", "x1": "", "t": ""} {
		o := &object{vals: map[string]any{}}
		o.set("id", id)
		if got := threadOf(o); got != want {
			t.Errorf("threadOf(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestPyJSONKeepsOrderAndPythonFormat(t *testing.T) {
	v, err := decodeJSON(strings.NewReader(`{"z":1,"a":[1.0,1e5,1e-5,2.5e16,{}],"s":"é\u0001\"","e":[],"n":null,"b":true}`))
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "z": 1,
  "a": [
    1.0,
    100000.0,
    1e-05,
    2.5e+16,
    {}
  ],
  "s": "é\u0001\"",
  "e": [],
  "n": null,
  "b": true
}`
	if got := pyJSON(v, false); got != want {
		t.Errorf("pyJSON =\n%s\nwant\n%s", got, want)
	}
	if got := pyJSON("é😀", true); got != `"`+`\`+`u00e9`+`\`+`ud83d`+`\`+`ude00"` {
		t.Errorf("ascii pyJSON = %s", got)
	}
}

func TestDecodeJSONRejectsExtraData(t *testing.T) {
	if _, err := decodeJSON(strings.NewReader(`{} {}`)); err == nil {
		t.Fatal("want error for extra data")
	}
}

func TestPyStr(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{{nil, "None"}, {true, "True"}, {json.Number("1"), "1"}, {json.Number("1.50"), "1.5"}, {"x", "x"}} {
		if got := pyStr(c.in); got != c.want {
			t.Errorf("pyStr(%v) = %q, want %q", c.in, got, c.want)
		}
	}
	if got := title("assistant"); got != "Assistant" {
		t.Errorf("title = %q", got)
	}
}

func TestRenderMCPAppArgs(t *testing.T) {
	st := &store{cloud: &object{vals: map[string]any{}}}
	e, _ := decodeJSON(strings.NewReader(`{"kind":"mcp-app","serverName":"s","toolName":"t","toolArgumentsJson":"{\"q\":\"x\"}"}`))
	who, body, f := st.render(e.(*object))
	if who != "Bot" || f != nil || body != "🧩 MCP app **s / t**\n\n```json\n{\n  \"q\": \"x\"\n}\n```" {
		t.Errorf("render = %q %q %v", who, body, f)
	}
}
