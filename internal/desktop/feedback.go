package desktop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime/debug"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/feedback"
	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/settings"
)

// AppVersion goes into each chat rating's metadata: the git revision the
// app was built from (Go stamps it), or "dev".
var AppVersion = buildRevision()

func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	rev, dirty := "", ""
	for _, s := range info.Settings {
		switch {
		case s.Key == "vcs.revision" && len(s.Value) >= 7:
			rev = s.Value[:7]
		case s.Key == "vcs.modified" && s.Value == "true":
			dirty = "-dirty"
		}
	}
	return or(rev, "dev") + dirty
}

// SaveLangfuse stores the Langfuse host and key pair (spec 105). An empty
// secret keeps the saved one; clear removes both keys.
func (s *Service) SaveLangfuse(host, publicKey, secretKey string, clear bool) (SettingsView, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	if path == "" {
		return SettingsView{}, errors.New("settings are not available")
	}
	h, err := feedback.NormalizeHost(host)
	if err != nil {
		return SettingsView{}, err
	}
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	saved, err := settings.Load(path)
	if err != nil {
		return SettingsView{}, err
	}
	saved.LangfuseHost = ""
	if h != feedback.DefaultHost {
		saved.LangfuseHost = h
	}
	if clear {
		saved.LangfusePublicKey, saved.LangfuseSecretKey = "", ""
	} else {
		if pk := strings.TrimSpace(publicKey); pk != "" {
			saved.LangfusePublicKey = pk
		}
		if sk := strings.TrimSpace(secretKey); sk != "" {
			saved.LangfuseSecretKey = sk
		}
	}
	if err := settings.Save(path, saved); err != nil {
		return SettingsView{}, err
	}
	return s.Settings(), nil
}

// TestLangfuse checks keys against Langfuse and returns the project name.
// Empty fields fall back to the saved values, so a saved secret can be
// tested without typing it again.
func (s *Service) TestLangfuse(host, publicKey, secretKey string) (string, error) {
	c, err := s.langfuse()
	if err != nil && !errors.Is(err, errNoLangfuse) {
		return "", err
	}
	if h := strings.TrimSpace(host); h != "" {
		c.Host = h
	}
	if pk := strings.TrimSpace(publicKey); pk != "" {
		c.PublicKey = pk
	}
	if sk := strings.TrimSpace(secretKey); sk != "" {
		c.SecretKey = sk
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return c.Project(ctx)
}

var errNoLangfuse = errors.New("set up Langfuse in Settings to report chats")

// langfuse is a client with the saved settings; errNoLangfuse if no keys.
func (s *Service) langfuse() (*feedback.Client, error) {
	s.mu.Lock()
	path := s.settings.Path
	s.mu.Unlock()
	c := &feedback.Client{Host: feedback.DefaultHost, HTTP: s.feedbackHTTP}
	if path == "" {
		return c, errNoLangfuse
	}
	saved, err := settings.Load(path)
	if err != nil {
		return c, err
	}
	c.Host = or(saved.LangfuseHost, feedback.DefaultHost)
	c.PublicKey, c.SecretKey = saved.LangfusePublicKey, saved.LangfuseSecretKey
	if c.PublicKey == "" || c.SecretKey == "" {
		return c, errNoLangfuse
	}
	return c, nil
}

// ReportSession rates a chat 👍 (up) or 👎 as a Langfuse session score with
// the agent, its revision and model, and the failure the user saw (spec 105).
// Rating the same chat again replaces the score.
func (s *Service) ReportSession(namespace, name, sessionID string, up bool, comment, errorText string) error {
	c, err := s.langfuse()
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	ref := kagent.Ref{Namespace: namespace, Name: name}
	sessions, err := s.api.Sessions(ctx, ref)
	if err != nil {
		return err
	}
	if !hasSession(sessions, sessionID) {
		return fmt.Errorf("chat %s is not one of %s's chats", sessionID, name)
	}
	md := map[string]string{"agent": namespace + "/" + name, "app": "pi-bot", "appVersion": AppVersion}
	if info, err := s.api.SessionInfo(ctx, sessionID); err == nil {
		md["revision"], md["sessionName"] = info.Revision, info.Name
	}
	if agents, err := s.api.Agents(ctx); err == nil {
		for _, a := range agents {
			if a.Ref == ref {
				md["harness"], md["modelConfig"] = a.Harness, a.ModelConfig
				if md["revision"] == "" {
					md["revision"] = a.Revision
				}
			}
		}
	}
	if e := strings.TrimSpace(errorText); e != "" {
		md["error"] = feedback.ClipError(e)
		md["errorRef"] = feedback.ErrorRef(e)
	}
	for k, v := range md {
		if v == "" {
			delete(md, k)
		}
	}
	if err := c.Send(ctx, feedback.Score{SessionID: sessionID, Up: up, Comment: comment, Metadata: md}); err != nil {
		return err
	}
	log.Printf("feedback sent for session %s", sessionID)
	return nil
}

func hasSession(list []kagent.Session, id string) bool {
	for _, x := range list {
		if x.ID == id {
			return true
		}
	}
	return false
}
