package browsercookies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Profile is one Chrome profile: its folder (the stable id) and the name the
// user sees in Chrome.
type Profile struct {
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

// ChromeDir is Chrome's user data folder on macOS.
func ChromeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "Application Support", "Google", "Chrome"), nil
}

// CookiesFile is the cookie store of one profile.
func CookiesFile(chromeDir, profileDir string) (string, error) {
	if profileDir == "" || profileDir != filepath.Base(profileDir) || strings.HasPrefix(profileDir, ".") {
		return "", fmt.Errorf("invalid Chrome profile %q", profileDir)
	}
	return filepath.Join(chromeDir, profileDir, "Cookies"), nil
}

// Profiles lists the profiles in Chrome's Local State that have a cookie
// store, Default first, then by name.
func Profiles(chromeDir string) ([]Profile, error) {
	b, err := os.ReadFile(filepath.Join(chromeDir, "Local State"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("Chrome isn't installed (no %s)", chromeDir)
	}
	if err != nil {
		return nil, err
	}
	var state struct {
		Profile struct {
			InfoCache map[string]struct {
				Name string `json:"name"`
			} `json:"info_cache"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return nil, fmt.Errorf("read Chrome Local State: %w", err)
	}
	var out []Profile
	for dir, info := range state.Profile.InfoCache {
		if _, err := os.Stat(filepath.Join(chromeDir, dir, "Cookies")); err != nil {
			continue
		}
		name := info.Name
		if name == "" {
			name = dir
		}
		out = append(out, Profile{Dir: dir, Name: name})
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Dir == "Default") != (out[j].Dir == "Default") {
			return out[i].Dir == "Default"
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Keychain reads a generic password with macOS's security tool, which shows
// the system's own consent prompt the first time.
type Keychain struct {
	Service, Account string
}

// ChromeKeychain is the Keychain item Chrome encrypts cookies with.
var ChromeKeychain = Keychain{Service: "Chrome Safe Storage", Account: "Chrome"}

// Key implements KeySource.
func (k Keychain) Key(ctx context.Context) ([]byte, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-w", "-s", k.Service, "-a", k.Account).Output()
	if err != nil {
		return nil, fmt.Errorf("PiBot needs access to %q in Keychain: %w", k.Service, err)
	}
	return []byte(strings.TrimRight(string(out), "\n")), nil
}
