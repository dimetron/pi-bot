package grokbot

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// seal is the inverse of unseal: the app's Electron safeStorage format.
func seal(t *testing.T, password, plaintext string) string {
	t.Helper()
	key, err := pbkdf2.Key(sha1.New, password, []byte("saltysalt"), 1003, 16)
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plaintext)%aes.BlockSize
	pt := append([]byte(plaintext), strings.Repeat(string(rune(pad)), pad)...)
	out := make([]byte, len(pt))
	cipher.NewCBCEncrypter(block, []byte("                ")).CryptBlocks(out, pt)
	return base64.StdEncoding.EncodeToString(append([]byte("v10"), out...))
}

func TestUnsealRoundTrip(t *testing.T) {
	const pw = "keychain-password"
	for _, want := range []string{"a", "short", strings.Repeat("x", 55), "é and 漢字"} {
		got, err := unseal(pw, seal(t, pw, want))
		if err != nil {
			t.Fatalf("unseal(%q): %v", want, err)
		}
		if got != want {
			t.Errorf("unseal = %q, want %q", got, want)
		}
	}
}

func TestUnsealRejects(t *testing.T) {
	const pw = "pw"
	tests := map[string]string{
		"empty":        "",
		"not base64":   "!!!",
		"wrong prefix": base64.StdEncoding.EncodeToString([]byte("v11abcdefghijklmnop")),
		"short":        base64.StdEncoding.EncodeToString([]byte("v10ab")),
	}
	for name, sealed := range tests {
		if _, err := unseal(pw, sealed); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	// Right format, wrong password: padding check should reject it.
	if _, err := unseal("other", seal(t, pw, "secret value")); err == nil {
		t.Error("wrong password: expected an error")
	}
}

func TestJWtExpiry(t *testing.T) {
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1800000000}`))
	token := "h." + payload + ".s"
	got, err := jwtExpiry(token)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unix() != 1800000000 {
		t.Errorf("expiry = %d, want 1800000000", got.Unix())
	}
	if _, err := jwtExpiry("not-a-jwt"); err == nil {
		t.Error("expected an error for a malformed token")
	}
}

func TestOpeningReadsSealedAccount(t *testing.T) {
	const pw = "pw"
	dir := t.TempDir()
	accounts := map[string]any{
		"active": "acct-1",
		"accounts": map[string]any{
			"acct-1": map[string]any{
				"cursor-access-token":    seal(t, pw, "h.eyJleHAiOjE4MDAwMDAwMDB9.s"),
				"cursor-account-profile": seal(t, pw, `{"email":"a@b.c","name":"A"}`),
			},
		},
	}
	raw, err := json.Marshal(accounts)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]any{"cursor-accounts": string(raw)}
	b, _ := json.Marshal(secrets)
	if err := os.WriteFile(filepath.Join(dir, "sand-secrets.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}

	// Bypass the Keychain: the test asserts the file parsing, not keychain access.
	client, acct, err := openingWithPassword(context.Background(), dir, pw)
	if err != nil {
		t.Fatal(err)
	}
	if acct.Email != "a@b.c" {
		t.Errorf("email = %q", acct.Email)
	}
	if client.token == "" {
		t.Error("token was not decrypted")
	}
	if client.token != acct.Token {
		t.Error("client and account tokens differ")
	}
}

func TestRoutineParsedRecord(t *testing.T) {
	r := Routine{
		RoutineID: "morning",
		RecordJSON: `{"id":"morning","name":"Morning","prompt":"Do the thing",
			"trigger":{"type":"cron","schedule":"CRON_TZ=Europe/Prague 0 8 * * 1-5"}}`,
	}
	rec, err := r.ParsedRecord()
	if err != nil {
		t.Fatal(err)
	}
	if rec.Prompt != "Do the thing" {
		t.Errorf("prompt = %q", rec.Prompt)
	}
	if rec.Trigger.Schedule != "CRON_TZ=Europe/Prague 0 8 * * 1-5" {
		t.Errorf("schedule = %q", rec.Trigger.Schedule)
	}
	if _, err := (Routine{RoutineID: "x"}).ParsedRecord(); err == nil {
		t.Error("expected an error when recordJson is empty")
	}
}

func TestAllTranscriptsPaginates(t *testing.T) {
	// 250 entries served 100 at a time, newest first, so paging needs
	// three calls and stops on the short one.
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		var in struct {
			BeforeSeq int64 `json:"beforeSeq"`
			Limit     int   `json:"limit"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		hits++

		hi := int64(250)
		if in.BeforeSeq > 0 {
			hi = in.BeforeSeq - 1
		}
		lo := hi - int64(in.Limit) + 1
		if lo < 1 {
			lo = 1
		}
		var entries []Entry
		for seq := hi; seq >= lo; seq-- {
			entries = append(entries, Entry{
				Seq:       seq,
				EntryKind: "message",
				Body: base64.StdEncoding.EncodeToString([]byte(
					`{"kind":"message","id":"t0u","role":"user","content":"x"}`)),
			})
		}
		json.NewEncoder(w).Encode(map[string]any{"entries": entries, "generation": "1"})
	}))
	defer srv.Close()

	c := &Client{Endpoint: srv.URL, HTTP: srv.Client(), token: "test-token"}
	got, err := c.AllTranscripts(context.Background(), "uuid", 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 250 {
		t.Errorf("entries = %d, want 250", len(got))
	}
	if hits != 3 {
		t.Errorf("requests = %d, want 3", hits)
	}
	if got[0].Seq != 250 {
		t.Errorf("first seq = %d, want 250", got[0].Seq)
	}
}

func TestCallSurfacesServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"code":"invalid_argument","message":"agent id must be a UUID"}`))
	}))
	defer srv.Close()

	c := &Client{Endpoint: srv.URL, HTTP: srv.Client(), token: "t"}
	err := c.call(context.Background(), "ListGrokBotAgentRoutines", map[string]any{}, nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "agent id must be a UUID") {
		t.Errorf("error lost the server message: %v", err)
	}
}

func TestThreadAndSpeaker(t *testing.T) {
	tests := map[string]string{
		"t109s422":   "109",
		"t0u":        "0",
		"tbs0":       "b",
		"misc-entry": "misc",
		"":           "misc",
	}
	for id, want := range tests {
		if got := threadOf(id); got != want {
			t.Errorf("threadOf(%q) = %q, want %q", id, got, want)
		}
	}
	if got := speaker(TranscriptEntry{Kind: "message", Role: "user"}); got != "You" {
		t.Errorf("user speaker = %q", got)
	}
	if got := speaker(TranscriptEntry{Kind: "event"}); got != "Event" {
		t.Errorf("event speaker = %q", got)
	}
}

func TestRenderSendMessage(t *testing.T) {
	text := []byte(`{"kind":"send-message","message":{"type":"text","content":"hello"}}`)
	if got := renderSendMessage(text); got != "hello" {
		t.Errorf("text = %q", got)
	}
	att := []byte(`{"message":{"type":"attachment","file_name":"a.png"}}`)
	if got := renderSendMessage(att); !strings.Contains(got, "a.png") {
		t.Errorf("attachment = %q", got)
	}
	// An unknown shape must survive as JSON rather than vanish.
	unknown := []byte(`{"message":{"type":"???","x":1}}`)
	if got := renderSendMessage(unknown); !strings.Contains(got, "```json") {
		t.Errorf("unknown = %q", got)
	}
}

func TestSafeName(t *testing.T) {
	tests := map[string]string{
		"Chief of Staff": "Chief of Staff",
		"a/b:c*d":        "a_b_c_d",
		"../escape":      "_escape",
		"  spaced  ":     "spaced",
		"":               "unnamed",
		"///":            "___",
	}
	for in, want := range tests {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}
