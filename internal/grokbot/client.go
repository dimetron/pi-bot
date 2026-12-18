// Package grokbot talks to the Grok Bot backend (aiserver.v1.GrokBotService on
// api2.cursor.sh) with the token the desktop app already stores.
//
// The app keeps its access token in "sand-secrets.json" sealed by Electron's
// safeStorage, which on macOS is a Chromium-style "v10" AES-128-CBC blob keyed
// from the Keychain item "Grok Bot Safe Storage". Opening() decrypts it so a
// CLI can read the account's whole history, which the app's local store only
// caches a rolling window of.
//
// Tokens live only in the returned Client. Nothing here logs or stores them.
package grokbot

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultEndpoint is the backend the desktop app talks to.
const DefaultEndpoint = "https://api2.cursor.sh"

// KeychainService is the macOS Keychain item holding the safeStorage password.
const KeychainService = "Grok Bot Safe Storage"

// Client calls GrokBotService. It is safe for concurrent use.
type Client struct {
	Endpoint string
	HTTP     *http.Client

	token string
}

// Account is the active account in the app's local secret store.
type Account struct {
	ID     string
	Token  string
	Email  string
	Name   string
	Expiry time.Time
}

// Opening builds a Client from the Grok Bot app's local store under appDir and
// the macOS Keychain. appDir is usually
// ~/Library/Application Support/Grok Bot.
//
// The Keychain read happens in the caller's process; if macOS shows an access
// prompt it is the same one the app itself triggers.
func Opening(ctx context.Context, appDir string) (*Client, *Account, error) {
	password, err := keychainPassword(ctx)
	if err != nil {
		return nil, nil, err
	}
	return openingWithPassword(ctx, appDir, password)
}

// openingWithPassword is Opening with the safeStorage password supplied, so
// tests can avoid the Keychain.
func openingWithPassword(_ context.Context, appDir, password string) (*Client, *Account, error) {
	secrets, err := os.ReadFile(filepath.Join(appDir, "sand-secrets.json"))
	if err != nil {
		return nil, nil, fmt.Errorf("read sand-secrets.json: %w", err)
	}
	var store struct {
		CursorAccounts string `json:"cursor-accounts"`
	}
	if err := json.Unmarshal(secrets, &store); err != nil {
		return nil, nil, fmt.Errorf("parse sand-secrets.json: %w", err)
	}

	var accounts struct {
		Active   string                    `json:"active"`
		Accounts map[string]map[string]any `json:"accounts"`
	}
	if err := json.Unmarshal([]byte(store.CursorAccounts), &accounts); err != nil {
		return nil, nil, fmt.Errorf("parse cursor-accounts: %w", err)
	}
	active, ok := accounts.Accounts[accounts.Active]
	if !ok {
		return nil, nil, errors.New("no active account in cursor-accounts")
	}

	token, err := unseal(password, stringField(active, "cursor-access-token"))
	if err != nil {
		return nil, nil, fmt.Errorf("unseal access token: %w", err)
	}
	acct := &Account{ID: accounts.Active, Token: token}
	if profile, err := unseal(password, stringField(active, "cursor-account-profile")); err == nil {
		var p struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		}
		if json.Unmarshal([]byte(profile), &p) == nil {
			acct.Email, acct.Name = p.Email, p.Name
		}
	}
	if exp, err := jwtExpiry(token); err == nil {
		acct.Expiry = exp
	}

	return &Client{
		Endpoint: DefaultEndpoint,
		HTTP:     &http.Client{Timeout: 60 * time.Second},
		token:    token,
	}, acct, nil
}

func stringField(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// keychainPassword runs `security find-generic-password` for the app's
// safeStorage key. `-w` prints the password without the attribute listing.
func keychainPassword(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "security", "find-generic-password",
		"-s", KeychainService, "-w").Output()
	if err != nil {
		return "", fmt.Errorf("read Keychain item %q: %w", KeychainService, err)
	}
	pw := strings.TrimRight(string(out), "\r\n")
	if pw == "" {
		return "", fmt.Errorf("Keychain item %q is empty", KeychainService)
	}
	return pw, nil
}

// unseal decrypts a Chromium "v10" blob: AES-128-CBC with a PBKDF2-SHA1 key
// (1003 iterations, salt "saltysalt") and an IV of 16 spaces, PKCS#7 padded.
func unseal(password, sealed string) (string, error) {
	if sealed == "" {
		return "", errors.New("no sealed value")
	}
	ct, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	if len(ct) < 3 || string(ct[:3]) != "v10" {
		return "", fmt.Errorf("unexpected seal prefix %q", string(ct[:min(3, len(ct))]))
	}
	ct = ct[3:]
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return "", fmt.Errorf("ciphertext is not block aligned (%d bytes)", len(ct))
	}
	key, err := pbkdf2.Key(sha1.New, password, []byte("saltysalt"), 1003, 16)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, []byte("                ")).CryptBlocks(out, ct)
	pad := int(out[len(out)-1])
	if pad <= 0 || pad > aes.BlockSize || pad > len(out) {
		return "", errors.New("bad PKCS#7 padding")
	}
	return string(out[:len(out)-pad]), nil
}

// jwtExpiry reads the exp claim without verifying the signature. The token is
// only ever sent back to the issuer, so validation there is what matters.
func jwtExpiry(token string) (time.Time, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, errors.New("not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, err
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return time.Time{}, err
	}
	if claims.Exp == 0 {
		return time.Time{}, errors.New("no exp claim")
	}
	return time.Unix(int64(claims.Exp), 0), nil
}

// call posts one Connect unary request. Bodies are JSON: protobuf would need
// the generated schema, and the server's JSON decoder accepts the same fields.
func (c *Client) call(ctx context.Context, method string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	} else {
		body = strings.NewReader("{}")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimSuffix(c.Endpoint, "/")+"/aiserver.v1.GrokBotService/"+method, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: read body: %w", method, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s: %s", method, resp.Status, firstLine(raw))
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: decode: %w", method, err)
	}
	return nil
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
