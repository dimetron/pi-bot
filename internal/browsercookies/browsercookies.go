// Package browsercookies reads the Mac's Chrome cookie store so PiBot can copy
// chosen sign-ins into the agent computer's Chromium (spec 108).
//
// Chrome keeps cookies in a SQLite file per profile. On macOS each value is
// encrypted as "v10" + AES-128-CBC with a key derived from the Keychain item
// "Chrome Safe Storage"; since cookie DB version 24 the plaintext starts with
// SHA-256 of the cookie's host. Cookies come out as CDP Network.CookieParam, so
// desktop-gw can hand them to Storage.setCookies unchanged.
//
// Values exist only in the returned slice. Nothing here logs or stores them.
package browsercookies

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure Go, no cgo
)

// Cookie is a CDP Network.CookieParam. Expires is Unix seconds; 0 means a
// session cookie.
type Cookie struct {
	Name         string        `json:"name"`
	Value        string        `json:"value"`
	Domain       string        `json:"domain"`
	Path         string        `json:"path"`
	Secure       bool          `json:"secure"`
	HTTPOnly     bool          `json:"httpOnly"`
	SameSite     string        `json:"sameSite,omitempty"`
	Expires      float64       `json:"expires,omitempty"`
	Priority     string        `json:"priority,omitempty"`
	SourceScheme string        `json:"sourceScheme,omitempty"`
	SourcePort   int           `json:"sourcePort,omitempty"`
	PartitionKey *PartitionKey `json:"partitionKey,omitempty"`
}

// PartitionKey is CDP's CookiePartitionKey for partitioned (CHIPS) cookies.
type PartitionKey struct {
	TopLevelSite         string `json:"topLevelSite"`
	HasCrossSiteAncestor bool   `json:"hasCrossSiteAncestor"`
}

// Skipped counts cookies that were read but not returned, by reason.
type Skipped map[string]int

// Reasons for Skipped.
const (
	SkipExpired       = "expired"
	SkipUnknownFormat = "unknown format"
	SkipDecrypt       = "decrypt failed"
	SkipHostMismatch  = "host checksum mismatch"
)

// KeySource returns the "Chrome Safe Storage" password.
type KeySource interface {
	Key(ctx context.Context) ([]byte, error)
}

// Read decrypts the cookies of one profile's Cookies file whose host belongs
// to one of sites (see Site). The file is copied first, because Chrome holds
// a lock on it while running.
func Read(ctx context.Context, cookiesFile string, sites []string, keys KeySource, now time.Time) ([]Cookie, Skipped, error) {
	want := map[string]bool{}
	for _, s := range sites {
		want[Site(s)] = true
	}
	if len(want) == 0 {
		return nil, Skipped{}, nil
	}
	password, err := keys.Key(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("Chrome Safe Storage key: %w", err)
	}
	key, err := pbkdf2.Key(sha1.New, string(password), []byte("saltysalt"), 1003, 16)
	if err != nil {
		return nil, nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}

	db, cleanup, err := openCopy(cookiesFile)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	version, err := dbVersion(db)
	if err != nil {
		return nil, nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT host_key, top_frame_site_key, name, value, encrypted_value, path,
		expires_utc, is_secure, is_httponly, has_expires, priority, samesite, source_scheme, source_port,
		has_cross_site_ancestor FROM cookies`)
	if err != nil {
		return nil, nil, fmt.Errorf("read cookies: %w", err)
	}
	defer rows.Close()

	var out []Cookie
	skipped := Skipped{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.host, &r.topFrame, &r.name, &r.value, &r.encrypted, &r.path, &r.expires,
			&r.secure, &r.httpOnly, &r.hasExpires, &r.priority, &r.sameSite, &r.scheme, &r.port, &r.crossSite); err != nil {
			return nil, nil, fmt.Errorf("read cookies: %w", err)
		}
		if !want[Site(r.host)] {
			continue
		}
		c, reason := r.cookie(block, version, now)
		if reason != "" {
			skipped[reason]++
			continue
		}
		out = append(out, c)
	}
	return out, skipped, rows.Err()
}

// Sites counts the cookies per site in a Cookies file. It needs no key, so
// listing sites never triggers the Keychain prompt.
func Sites(ctx context.Context, cookiesFile string) (map[string]int, error) {
	db, cleanup, err := openCopy(cookiesFile)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	rows, err := db.QueryContext(ctx, `SELECT host_key, count(*) FROM cookies GROUP BY host_key`)
	if err != nil {
		return nil, fmt.Errorf("read cookies: %w", err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var host string
		var n int
		if err := rows.Scan(&host, &n); err != nil {
			return nil, err
		}
		out[Site(host)] += n
	}
	return out, rows.Err()
}

type row struct {
	host, topFrame, name, value, path       string
	encrypted                               []byte
	expires                                 int64
	secure, httpOnly, hasExpires, crossSite bool
	priority, sameSite, scheme, port        int
}

// chromeEpoch is 1601-01-01 in Unix seconds; Chrome times are µs since then.
const chromeEpoch = 11644473600

func (r row) cookie(block cipher.Block, version int, now time.Time) (Cookie, string) {
	var expires float64
	if r.hasExpires && r.expires > 0 {
		expires = float64(r.expires)/1e6 - chromeEpoch
		if expires <= float64(now.Unix()) {
			return Cookie{}, SkipExpired
		}
	}
	value := r.value
	if len(r.encrypted) > 0 {
		v, reason := decrypt(block, r.encrypted, r.host, version)
		if reason != "" {
			return Cookie{}, reason
		}
		value = v
	}
	c := Cookie{
		Name: r.name, Value: value, Domain: r.host, Path: r.path,
		Secure: r.secure, HTTPOnly: r.httpOnly, Expires: expires,
		SameSite:     pick(r.sameSite, map[int]string{0: "None", 1: "Lax", 2: "Strict"}),
		Priority:     pick(r.priority, map[int]string{0: "Low", 1: "Medium", 2: "High"}),
		SourceScheme: pick(r.scheme, map[int]string{0: "Unset", 1: "NonSecure", 2: "Secure"}),
	}
	if r.port > 0 && r.port <= 65535 {
		c.SourcePort = r.port
	}
	if r.topFrame != "" {
		c.PartitionKey = &PartitionKey{TopLevelSite: r.topFrame, HasCrossSiteAncestor: r.crossSite}
	}
	return c, ""
}

func pick(v int, names map[int]string) string { return names[v] }

func decrypt(block cipher.Block, enc []byte, host string, version int) (string, string) {
	if !bytes.HasPrefix(enc, []byte("v10")) {
		return "", SkipUnknownFormat
	}
	data := enc[3:]
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return "", SkipDecrypt
	}
	iv := bytes.Repeat([]byte{' '}, aes.BlockSize)
	plain := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, data)
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(plain) || !bytes.Equal(plain[len(plain)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return "", SkipDecrypt
	}
	plain = plain[:len(plain)-pad]
	if version >= 24 {
		sum := sha256.Sum256([]byte(host))
		if len(plain) < len(sum) || !bytes.Equal(plain[:len(sum)], sum[:]) {
			return "", SkipHostMismatch
		}
		plain = plain[len(sum):]
	}
	return string(plain), ""
}

func dbVersion(db *sql.DB) (int, error) {
	var v string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'version'`).Scan(&v); err != nil {
		return 0, fmt.Errorf("read cookie DB version: %w", err)
	}
	return strconv.Atoi(v)
}

// openCopy copies the Cookies file (and its journal or WAL, if any) to a
// private temp dir and opens the copy. It isn't opened read-only: a copy taken
// mid-write has a hot journal that SQLite must roll back first. cleanup closes
// it and removes the copy.
func openCopy(cookiesFile string) (*sql.DB, func(), error) {
	dir, err := os.MkdirTemp("", "pibot-cookies-")
	if err != nil {
		return nil, nil, err
	}
	remove := func() { os.RemoveAll(dir) }
	dst := filepath.Join(dir, "Cookies")
	if err := copyFile(cookiesFile, dst); err != nil {
		remove()
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, fmt.Errorf("no Chrome cookie store at %s", cookiesFile)
		}
		return nil, nil, err
	}
	for _, suffix := range []string{"-journal", "-wal"} {
		if err := copyFile(cookiesFile+suffix, dst+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			remove()
			return nil, nil, err
		}
	}
	db, err := sql.Open("sqlite", "file:"+dst)
	if err != nil {
		remove()
		return nil, nil, err
	}
	return db, func() { db.Close(); remove() }, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Site groups a cookie host into the site the user ticks: the registrable
// domain (eTLD+1). ".mail.google.com" and "accounts.google.com" are both
// "google.com"; "bbc.co.uk" stays "bbc.co.uk". Only a short built-in list of
// multi-label suffixes is known; anything else groups by its last two labels.
func Site(host string) string {
	h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(host), "."))
	labels := strings.Split(h, ".")
	if len(labels) <= 2 || isIP(h) {
		return h
	}
	n := 2
	if multiLabelSuffixes[strings.Join(labels[len(labels)-2:], ".")] {
		n = 3
	}
	return strings.Join(labels[len(labels)-n:], ".")
}

func isIP(h string) bool {
	for _, r := range h {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

var multiLabelSuffixes = map[string]bool{
	"co.uk": true, "org.uk": true, "ac.uk": true, "gov.uk": true,
	"com.au": true, "net.au": true, "org.au": true,
	"co.jp": true, "ne.jp": true, "co.kr": true, "co.nz": true, "co.za": true, "co.in": true,
	"com.br": true, "com.mx": true, "com.tr": true, "com.cn": true, "com.hk": true, "com.sg": true,
	"com.ua": true, "org.ua": true, "in.ua": true, "kiev.ua": true, "kyiv.ua": true,
	"github.io": true, "pages.dev": true, "vercel.app": true, "netlify.app": true, "herokuapp.com": true,
	"ts.net": true, "blogspot.com": true, "appspot.com": true, "web.app": true, "firebaseapp.com": true,
}
