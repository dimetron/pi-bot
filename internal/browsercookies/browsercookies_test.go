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
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

type fakeKey string

func (k fakeKey) Key(context.Context) ([]byte, error) {
	if k == "" {
		return nil, errors.New("denied")
	}
	return []byte(k), nil
}

const password = "test-safe-storage"

var now = time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)

// encrypt does what Chrome does on macOS.
func encrypt(t *testing.T, host, value string, version int) []byte {
	t.Helper()
	key, err := pbkdf2.Key(sha1.New, password, []byte("saltysalt"), 1003, 16)
	if err != nil {
		t.Fatal(err)
	}
	plain := []byte(value)
	if version >= 24 {
		sum := sha256.Sum256([]byte(host))
		plain = append(sum[:], plain...)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, _ := aes.NewCipher(key)
	out := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte{' '}, aes.BlockSize)).CryptBlocks(out, plain)
	return append([]byte("v10"), out...)
}

func chromeTime(t time.Time) int64 { return (t.Unix() + chromeEpoch) * 1e6 }

type fixtureRow struct {
	host, topFrame, name, path string
	enc                        []byte
	expires                    time.Time // zero: session cookie
	secure, httpOnly           bool
	sameSite, priority, scheme int
	port                       int
}

// fixture writes a Cookies file with Chrome's schema.
func fixture(t *testing.T, version int, rows []fixtureRow) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Cookies")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE meta(key LONGVARCHAR NOT NULL UNIQUE PRIMARY KEY, value LONGVARCHAR)`,
		`INSERT INTO meta VALUES ('version', '` + strconv.Itoa(version) + `')`,
		`CREATE TABLE cookies(creation_utc INTEGER NOT NULL,host_key TEXT NOT NULL,top_frame_site_key TEXT NOT NULL,name TEXT NOT NULL,value TEXT NOT NULL,encrypted_value BLOB NOT NULL,path TEXT NOT NULL,expires_utc INTEGER NOT NULL,is_secure INTEGER NOT NULL,is_httponly INTEGER NOT NULL,last_access_utc INTEGER NOT NULL,has_expires INTEGER NOT NULL,is_persistent INTEGER NOT NULL,priority INTEGER NOT NULL,samesite INTEGER NOT NULL,source_scheme INTEGER NOT NULL,source_port INTEGER NOT NULL,last_update_utc INTEGER NOT NULL,source_type INTEGER NOT NULL,has_cross_site_ancestor INTEGER NOT NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		var exp int64
		has := !r.expires.IsZero()
		if has {
			exp = chromeTime(r.expires)
		}
		if _, err := db.Exec(`INSERT INTO cookies VALUES (0,?,?,?,'',?,?,?,?,?,0,?,?,?,?,?,?,0,0,0)`,
			r.host, r.topFrame, r.name, r.enc, r.path, exp, r.secure, r.httpOnly, has, has, r.priority, r.sameSite, r.scheme, r.port); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestReadDecryptsAndMaps(t *testing.T) {
	for _, version := range []int{23, 24} {
		t.Run("v"+strconv.Itoa(version), func(t *testing.T) {
			later := now.Add(48 * time.Hour)
			path := fixture(t, version, []fixtureRow{
				{host: ".github.com", name: "user_session", path: "/", enc: encrypt(t, ".github.com", "secret-1", version),
					expires: later, secure: true, httpOnly: true, sameSite: 1, priority: 1, scheme: 2, port: 443},
				{host: "mail.google.com", name: "SID", path: "/mail", enc: encrypt(t, "mail.google.com", "secret-2", version), sameSite: 0, scheme: 2, port: 443},
				{host: "example.org", name: "other", path: "/", enc: encrypt(t, "example.org", "nope", version)},
			})
			got, skipped, err := Read(context.Background(), path, []string{"github.com", "google.com"}, fakeKey(password), now)
			if err != nil {
				t.Fatal(err)
			}
			if len(skipped) != 0 {
				t.Errorf("skipped = %v", skipped)
			}
			if len(got) != 2 {
				t.Fatalf("got %d cookies, want 2: %+v", len(got), got)
			}
			gh := got[0]
			if gh.Value != "secret-1" || gh.Domain != ".github.com" || !gh.Secure || !gh.HTTPOnly || gh.SameSite != "Lax" ||
				gh.Priority != "Medium" || gh.SourceScheme != "Secure" || gh.SourcePort != 443 || gh.Expires != float64(later.Unix()) {
				t.Errorf("github cookie = %+v", gh)
			}
			g := got[1]
			if g.Value != "secret-2" || g.Expires != 0 || g.SameSite != "None" || g.Path != "/mail" {
				t.Errorf("google session cookie = %+v", g)
			}
		})
	}
}

func TestReadSkips(t *testing.T) {
	path := fixture(t, 24, []fixtureRow{
		{host: "a.com", name: "old", enc: encrypt(t, "a.com", "x", 24), expires: now.Add(-time.Hour)},
		{host: "a.com", name: "v11", enc: append([]byte("v11"), make([]byte, 16)...)},
		{host: "a.com", name: "wronghost", enc: encrypt(t, "b.a.com", "x", 24)},
		{host: "a.com", name: "badlen", enc: []byte("v10abc")},
		{host: "a.com", name: "ok", enc: encrypt(t, "a.com", "fine", 24),
			topFrame: "https://a.com"},
	})
	got, skipped, err := Read(context.Background(), path, []string{"a.com"}, fakeKey(password), now)
	if err != nil {
		t.Fatal(err)
	}
	want := Skipped{SkipExpired: 1, SkipUnknownFormat: 1, SkipHostMismatch: 1, SkipDecrypt: 1}
	for k, v := range want {
		if skipped[k] != v {
			t.Errorf("skipped[%q] = %d, want %d (all: %v)", k, skipped[k], v, skipped)
		}
	}
	if len(got) != 1 || got[0].Value != "fine" || got[0].PartitionKey == nil || got[0].PartitionKey.TopLevelSite != "https://a.com" {
		t.Errorf("got %+v", got)
	}
}

func TestReadWrongKey(t *testing.T) {
	path := fixture(t, 24, []fixtureRow{{host: "a.com", name: "n", enc: encrypt(t, "a.com", "x", 24)}})
	got, skipped, err := Read(context.Background(), path, []string{"a.com"}, fakeKey("wrong"), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || skipped[SkipDecrypt]+skipped[SkipHostMismatch] != 1 {
		t.Errorf("got %v, skipped %v", got, skipped)
	}
}

func TestReadKeyDeniedAndNoSites(t *testing.T) {
	path := fixture(t, 24, nil)
	if _, _, err := Read(context.Background(), path, []string{"a.com"}, fakeKey(""), now); err == nil {
		t.Error("want an error when the Keychain denies the key")
	}
	// No sites: nothing is read, and the Keychain isn't asked.
	got, _, err := Read(context.Background(), path, nil, fakeKey(""), now)
	if err != nil || got != nil {
		t.Errorf("no sites: got %v, %v", got, err)
	}
}

func TestSitesNeedsNoKeyAndLeavesNoCopy(t *testing.T) {
	path := fixture(t, 24, []fixtureRow{
		{host: ".google.com", name: "a", enc: []byte("v10")},
		{host: "accounts.google.com", name: "b", enc: []byte("v10")},
		{host: "bbc.co.uk", name: "c", enc: []byte("v10")},
	})
	before, _ := filepath.Glob(filepath.Join(os.TempDir(), "pibot-cookies-*"))
	got, err := Sites(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if got["google.com"] != 2 || got["bbc.co.uk"] != 1 || len(got) != 2 {
		t.Errorf("Sites = %v", got)
	}
	after, _ := filepath.Glob(filepath.Join(os.TempDir(), "pibot-cookies-*"))
	if len(after) > len(before) {
		t.Errorf("temp copy left behind: %v", after)
	}
}

func TestSite(t *testing.T) {
	for in, want := range map[string]string{
		".mail.google.com":     "google.com",
		"github.com":           "github.com",
		"localhost":            "localhost",
		"news.bbc.co.uk":       "bbc.co.uk",
		"x.dimetron.github.io": "dimetron.github.io",
		"192.168.1.10":         "192.168.1.10",
		".Rozetka.COM.UA":      "rozetka.com.ua",
	} {
		if got := Site(in); got != want {
			t.Errorf("Site(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProfiles(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"Default", "Profile 1", "Profile 3"} {
		os.MkdirAll(filepath.Join(dir, p), 0o700)
		os.WriteFile(filepath.Join(dir, p, "Cookies"), nil, 0o600)
	}
	os.WriteFile(filepath.Join(dir, "Local State"), []byte(`{"profile":{"info_cache":{
		"Profile 3":{"name":"Work"},"Default":{"name":"Personal"},"Profile 1":{"name":"Alt"},"Profile 9":{"name":"Gone"}}}}`), 0o600)
	got, err := Profiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []Profile{{"Default", "Personal"}, {"Profile 1", "Alt"}, {"Profile 3", "Work"}}
	if len(got) != len(want) {
		t.Fatalf("Profiles = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Profiles[%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if _, err := Profiles(filepath.Join(dir, "missing")); err == nil {
		t.Error("want an error without Chrome")
	}
}

func TestCookiesFileRejectsPaths(t *testing.T) {
	for _, p := range []string{"", "../x", "a/b", ".hidden"} {
		if _, err := CookiesFile("/c", p); err == nil {
			t.Errorf("CookiesFile(%q) accepted", p)
		}
	}
	if got, err := CookiesFile("/c", "Profile 1"); err != nil || got != "/c/Profile 1/Cookies" {
		t.Errorf("CookiesFile = %q, %v", got, err)
	}
}

// Chrome may be mid-write: rows live only in the -wal file, with no -shm next
// to the copy. Read must still see them.
func TestReadSeesUncheckpointedWAL(t *testing.T) {
	path := fixture(t, 24, nil)
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{`PRAGMA journal_mode=WAL`, `PRAGMA wal_autocheckpoint=0`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO cookies VALUES (0,'a.com','','n','',?,'/',0,0,0,0,0,0,0,0,0,0,0,0,0)`, encrypt(t, "a.com", "walval", 24)); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path + "-wal"); err != nil || st.Size() == 0 {
		t.Fatalf("fixture has no WAL: %v", err)
	}
	got, _, err := Read(context.Background(), path, []string{"a.com"}, fakeKey(password), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Value != "walval" {
		t.Errorf("got %+v", got)
	}
}

// Chrome may be mid-transaction: the copy then has a hot -journal and a
// half-written DB. Read must roll it back and see the committed rows.
func TestReadRollsBackHotJournal(t *testing.T) {
	path := fixture(t, 24, []fixtureRow{{host: "a.com", name: "n", path: "/", enc: encrypt(t, "a.com", "committed", 24)}})
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA cache_size=1`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	big := bytes.Repeat([]byte("x"), 4096)
	for i := range 200 {
		if _, err := tx.Exec(`INSERT INTO cookies VALUES (0,'b.com','',?,'',?,'/',0,0,0,0,0,0,0,0,0,0,0,0,0)`, strconv.Itoa(i), big); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`UPDATE cookies SET path = '/changed' WHERE host_key = 'a.com'`); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path + "-journal"); err != nil || st.Size() == 0 {
		t.Fatalf("fixture has no hot journal: %v", err)
	}
	got, _, err := Read(context.Background(), path, []string{"a.com"}, fakeKey(password), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Value != "committed" || got[0].Path != "/" {
		t.Errorf("got %+v", got)
	}
}
