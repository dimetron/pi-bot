package feedback

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendPostsSessionScore(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/public/scores" {
			t.Errorf("request %s %s", r.Method, r.URL.Path)
		}
		if u, p, ok := r.BasicAuth(); !ok || u != "pk" || p != "sk" {
			t.Errorf("basic auth %q %q %v", u, p, ok)
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("body is not an array of scores: %s", b)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	c := &Client{Host: srv.URL, PublicKey: "pk", SecretKey: "sk"}
	err := c.Send(context.Background(), Score{
		SessionID: "s1", Up: false, Comment: "  too long  ",
		Metadata: map[string]string{"agent": "kagent/pi-go", "errorRef": "b6a6"},
		At:       time.Date(2026, 11, 15, 14, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("scores = %d", len(got))
	}
	s := got[0]
	want := map[string]any{
		"id": "pibot-chat-feedback-s1", "sessionId": "s1", "name": "user_feedback",
		"value": 0.0, "dataType": "BOOLEAN", "comment": "too long", "timestamp": "2026-11-15T14:00:00Z",
	}
	for k, v := range want {
		if s[k] != v {
			t.Errorf("%s = %v, want %v", k, s[k], v)
		}
	}
	if _, ok := s["traceId"]; ok {
		t.Error("a session score must not carry a traceId")
	}
	if md := s["metadata"].(map[string]any); md["agent"] != "kagent/pi-go" {
		t.Errorf("metadata = %v", md)
	}
}

func TestSendErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"accepted", http.StatusAccepted, `{}`, ""},
		{"partial ok", http.StatusMultiStatus, `{"accepted":1,"rejected":0,"errors":[]}`, ""},
		{"rejected", http.StatusMultiStatus, `{"accepted":0,"rejected":1,"errors":[{"message":"bad value"}]}`, "bad value"},
		{"unauthorized", http.StatusUnauthorized, `{"message":"Invalid credentials"}`, "refused (401)"},
		{"server", http.StatusBadRequest, `{"message":"sessionId required"}`, "sessionId required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			c := &Client{Host: srv.URL, PublicKey: "pk", SecretKey: "sk"}
			err := c.Send(context.Background(), Score{SessionID: "s1", Up: true})
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSendNeedsKeysAndHTTPS(t *testing.T) {
	if err := (&Client{Host: DefaultHost}).Send(context.Background(), Score{SessionID: "s"}); err == nil {
		t.Error("sent without keys")
	}
	c := &Client{Host: "http://langfuse.example.com", PublicKey: "pk", SecretKey: "sk"}
	if err := c.Send(context.Background(), Score{SessionID: "s"}); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("plain http host: %v", err)
	}
}

func TestProject(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/public/projects" {
			t.Errorf("path %s", r.URL.Path)
		}
		io.WriteString(w, `{"data":[{"id":"p1","name":"pi-bot"}]}`)
	}))
	defer srv.Close()
	c := &Client{Host: srv.URL, PublicKey: "pk", SecretKey: "sk"}
	name, err := c.Project(context.Background())
	if err != nil || name != "pi-bot" {
		t.Fatalf("Project = %q, %v", name, err)
	}
}

func TestErrorRef(t *testing.T) {
	msg := "agent run: 400 Bad Request: The prompt is too long: 1260371, model maximum context length: 1048576 (ref: b6a60df7-b8d0-4764-9eb0-dc45f238f24e)"
	if got := ErrorRef(msg); got != "b6a60df7-b8d0-4764-9eb0-dc45f238f24e" {
		t.Errorf("ErrorRef = %q", got)
	}
	if got := ErrorRef("plain failure"); got != "" {
		t.Errorf("ErrorRef = %q", got)
	}
}

func TestNormalizeHost(t *testing.T) {
	for in, want := range map[string]string{
		"":                               DefaultHost,
		"https://cloud.langfuse.com/":    "https://cloud.langfuse.com",
		"http://localhost:3000":          "http://localhost:3000",
		"http://langfuse.internal":       "",
		"https://u:p@cloud.langfuse.com": "",
	} {
		got, err := NormalizeHost(in)
		if want == "" {
			if err == nil {
				t.Errorf("NormalizeHost(%q) = %q, want error", in, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("NormalizeHost(%q) = %q, %v", in, got, err)
		}
	}
}
