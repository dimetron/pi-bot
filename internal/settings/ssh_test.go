package settings

import (
	"reflect"
	"testing"
)

func TestParseSSH(t *testing.T) {
	for in, want := range map[string]string{
		"k3s":                          "ssh://k3s",
		" admin@100.64.0.10 ":          "ssh://admin@100.64.0.10",
		"host.example:2222":            "ssh://host.example:2222",
		"ssh://me@dr-mac_studio.local": "ssh://me@dr-mac_studio.local",
	} {
		d, err := ParseSSH(in)
		if err != nil || d.String() != want {
			t.Errorf("ParseSSH(%q) = %q, %v; want %q", in, d.String(), err, want)
		}
	}
	for _, bad := range []string{"", "-oProxyCommand=sh", "k3s -v", "a b", "me:pw@k3s", "k3s:0", "k3s:70000", "k3s/path", "-l@k3s", "ssh://k3s?x"} {
		if d, err := ParseSSH(bad); err == nil {
			t.Errorf("ParseSSH(%q) = %+v; want error", bad, d)
		}
	}
	d, _ := ParseSSH("me@k3s:2222")
	if got := d.Args(); !reflect.DeepEqual(got, []string{"-p", "2222", "-l", "me", "--", "k3s"}) {
		t.Fatalf("args = %q", got)
	}
}

func TestNormalizeSSHProxy(t *testing.T) {
	p, err := NormalizeProxy(Proxy{Mode: ProxySSH, URL: "k3s"})
	if err != nil || p != (Proxy{Mode: ProxySSH, URL: "ssh://k3s"}) {
		t.Fatalf("p = %+v, %v", p, err)
	}
	if p.Host() != "ssh k3s" || p.Redacted() != "ssh://k3s" || p.HasPassword() {
		t.Fatalf("host %q, redacted %q", p.Host(), p.Redacted())
	}
	if _, err := NormalizeProxy(Proxy{Mode: ProxySSH, URL: "-oProxyCommand=x"}); err == nil {
		t.Fatal("want error")
	}
}
