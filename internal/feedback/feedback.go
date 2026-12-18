// Package feedback sends a user's 👍/👎 on a chat to Langfuse as a session
// score (spec 105). kagent has no feedback API, and the cluster already
// exports every trace to Langfuse, so the rating lives next to them.
package feedback

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// DefaultHost is Langfuse Cloud (EU), where observability/langfuse-otel exports.
const DefaultHost = "https://cloud.langfuse.com"

// ScoreName is Langfuse's conventional name for explicit user feedback.
const ScoreName = "user_feedback"

// Limits on what is sent, so a pasted log can't bloat a score.
const (
	maxComment = 2000
	maxError   = 1000
)

// Client posts scores with a project's key pair (HTTP Basic).
type Client struct {
	Host      string
	PublicKey string
	SecretKey string
	HTTP      *http.Client // nil means a client with a 10 s timeout
}

// Score is one rating of a whole kagent session.
type Score struct {
	SessionID string
	Up        bool
	Comment   string
	Metadata  map[string]string
	At        time.Time
}

// ID is the score's idempotency key: rating the same chat again replaces it.
func ID(sessionID string) string { return "pibot-chat-feedback-" + sessionID }

// NormalizeHost checks a Langfuse host and returns it without a trailing
// slash. Keys go over https only, except to a local Langfuse.
func NormalizeHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultHost, nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "":
		return "", errors.New("enter a Langfuse host such as https://cloud.langfuse.com")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "":
		return "", errors.New("leave out credentials, query and fragment")
	case u.Scheme == "https":
	case u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"):
	default:
		return "", errors.New("the Langfuse host must use https://")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

type scoreBody struct {
	ID        string            `json:"id"`
	SessionID string            `json:"sessionId"`
	Name      string            `json:"name"`
	Value     float64           `json:"value"`
	DataType  string            `json:"dataType"`
	Comment   string            `json:"comment,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
	Timestamp string            `json:"timestamp"`
}

// Send posts the score. Langfuse answers 202 when it is accepted and 207
// when part of the batch was rejected; both rejection and any 4xx/5xx are
// errors. There is no retry: the fixed id makes a repeat click safe.
func (c *Client) Send(ctx context.Context, s Score) error {
	if s.SessionID == "" {
		return errors.New("no chat to report")
	}
	value := 0.0
	if s.Up {
		value = 1
	}
	at := s.At
	if at.IsZero() {
		at = time.Now()
	}
	body, err := json.Marshal([]scoreBody{{
		ID: ID(s.SessionID), SessionID: s.SessionID, Name: ScoreName,
		Value: value, DataType: "BOOLEAN",
		Comment:   clip(strings.TrimSpace(s.Comment), maxComment),
		Metadata:  s.Metadata,
		Timestamp: at.UTC().Format(time.RFC3339),
	}})
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPost, "/api/public/scores", body)
	if err != nil {
		return err
	}
	if resp.status == http.StatusMultiStatus {
		var r struct {
			Rejected int `json:"rejected"`
			Errors   []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if json.Unmarshal(resp.body, &r) == nil && r.Rejected == 0 && len(r.Errors) == 0 {
			return nil
		}
		msg := strings.TrimSpace(string(resp.body))
		if len(r.Errors) > 0 && r.Errors[0].Message != "" {
			msg = r.Errors[0].Message
		}
		return fmt.Errorf("langfuse rejected the score: %s", clip(msg, 300))
	}
	return nil
}

// Project returns the name of the project the keys belong to.
func (c *Client) Project(ctx context.Context) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, "/api/public/projects", nil)
	if err != nil {
		return "", err
	}
	var r struct {
		Data []struct {
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.body, &r); err != nil {
		return "", fmt.Errorf("langfuse: unexpected answer: %w", err)
	}
	if len(r.Data) == 0 {
		return "", errors.New("langfuse: these keys belong to no project")
	}
	return r.Data[0].Name, nil
}

type response struct {
	status int
	body   []byte
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) (response, error) {
	if c.PublicKey == "" || c.SecretKey == "" {
		return response{}, errors.New("set up Langfuse in Settings first")
	}
	host, err := NormalizeHost(c.Host)
	if err != nil {
		return response{}, err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, host+path, rd)
	if err != nil {
		return response{}, err
	}
	req.SetBasicAuth(c.PublicKey, c.SecretKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return response{}, fmt.Errorf("langfuse: %w", err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode >= 300 && res.StatusCode != http.StatusMultiStatus {
		msg := strings.TrimSpace(string(b))
		var e struct {
			Message string `json:"message"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && (e.Message != "" || e.Error != "") {
			msg = strings.TrimSpace(e.Message + " " + e.Error)
		}
		if res.StatusCode == http.StatusUnauthorized {
			return response{}, errors.New("langfuse: the keys were refused (401)")
		}
		return response{}, fmt.Errorf("langfuse: %s: %s", res.Status, clip(msg, 300))
	}
	return response{status: res.StatusCode, body: b}, nil
}

var refRe = regexp.MustCompile(`\(?ref:\s*([0-9a-fA-F-]{8,})\)?`)

// ErrorRef pulls the "ref: <id>" a model provider puts in its error text.
func ErrorRef(text string) string {
	if m := refRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// ClipError shortens an error text for the score's metadata.
func ClipError(text string) string { return clip(strings.TrimSpace(text), maxError) }

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
