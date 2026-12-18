package desktop

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dimetron/pi-bot/internal/kagent"
)

type feedbackAPI struct {
	API
}

func (feedbackAPI) Sessions(context.Context, kagent.Ref) ([]kagent.Session, error) {
	return []kagent.Session{{ID: "s1"}}, nil
}

func (feedbackAPI) SessionInfo(_ context.Context, id string) (kagent.SessionInfo, error) {
	return kagent.SessionInfo{ID: id, Name: "show me URL", Revision: "rev-session"}, nil
}

func (feedbackAPI) Agents(context.Context) ([]kagent.Agent, error) {
	return []kagent.Agent{{Ref: kagent.Ref{Namespace: "kagent", Name: "pi-go"}, Harness: "pi-go", ModelConfig: "default-model-config", Revision: "rev-latest"}}, nil
}

func TestReportSession(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, sk, _ := r.BasicAuth(); sk != "sk-lf" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "settings.json")
	svc := New(feedbackAPI{}, "https://k.ts.net", nil, func(string, any) {})
	svc.ConfigureSettings(SettingsConfig{Path: path, Default: "https://k.ts.net"})
	svc.feedbackHTTP = srv.Client()

	if err := svc.ReportSession("kagent", "pi-go", "s1", false, "", ""); err == nil || !strings.Contains(err.Error(), "Settings") {
		t.Fatalf("want the set-up error, got %v", err)
	}
	view, err := svc.SaveLangfuse(srv.URL, "pk-lf", "sk-lf", false)
	if err != nil || !view.LangfuseKeySet || view.LangfuseHost != srv.URL {
		t.Fatalf("view = %+v, %v", view, err)
	}
	if b, _ := json.Marshal(view); strings.Contains(string(b), "sk-lf") {
		t.Fatal("the settings view leaks the secret key")
	}
	// An empty secret keeps the saved one.
	if view, err = svc.SaveLangfuse(srv.URL, "", "", false); err != nil || !view.LangfuseKeySet {
		t.Fatalf("view = %+v, %v", view, err)
	}

	if err := svc.ReportSession("kagent", "pi-go", "other", false, "", ""); err == nil {
		t.Fatal("rated a chat of another agent")
	}
	msg := "agent run: 400 Bad Request: The prompt is too long (ref: b6a60df7-b8d0-4764-9eb0-dc45f238f24e)"
	if err := svc.ReportSession("kagent", "pi-go", "s1", false, "context blew up", msg); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["sessionId"] != "s1" || got[0]["value"] != 0.0 || got[0]["comment"] != "context blew up" {
		t.Fatalf("score = %v", got)
	}
	md := got[0]["metadata"].(map[string]any)
	for k, v := range map[string]string{
		"agent": "kagent/pi-go", "harness": "pi-go", "modelConfig": "default-model-config",
		"revision": "rev-session", "sessionName": "show me URL", "error": msg,
		"errorRef": "b6a60df7-b8d0-4764-9eb0-dc45f238f24e", "app": "pi-bot",
	} {
		if md[k] != v {
			t.Errorf("metadata %s = %v, want %q", k, md[k], v)
		}
	}

	if view, err = svc.SaveLangfuse(srv.URL, "", "", true); err != nil || view.LangfuseKeySet {
		t.Fatalf("clear: view = %+v, %v", view, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("settings mode = %v", fi.Mode().Perm())
	}
}
