package kagent

import "testing"

func TestScopedTokenFollowsSetURL(t *testing.T) {
	c := NewScoped("https://kagent.example.ts.net", "tok", "https://kagent.example.ts.net", DefaultURL)
	for _, s := range []struct{ url, want string }{
		{"https://kagent.example.ts.net", "tok"},
		{"https://KAGENT.example.ts.net/", "tok"},
		{DefaultURL, "tok"},
		{"https://evil.example.com", ""}, // typed into Settings: no token
		{"http://kagent.example.ts.net.evil.com", ""},
		{"https://kagent.example.ts.net", "tok"}, // and back
	} {
		c.SetURL(s.url)
		if got := c.rpc().Token; got != s.want {
			t.Errorf("SetURL(%q): token %q, want %q", s.url, got, s.want)
		}
	}
	if New("https://any.example.com", "tok").rpc().Token != "tok" {
		t.Error("New keeps sending the token to its own URL")
	}
}
