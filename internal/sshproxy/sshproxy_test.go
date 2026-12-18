package sshproxy

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dimetron/pi-bot/internal/settings"
)

// TestHelperProcess is the fake ssh: it reads -D 127.0.0.1:<port> and serves
// SOCKS5 there, or fails like ssh does, per FAKE_SSH.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("FAKE_SSH") == "" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if f := os.Getenv("FAKE_SSH_ARGS"); f != "" {
		os.WriteFile(f, []byte(strings.Join(args, " ")), 0o600)
	}
	switch os.Getenv("FAKE_SSH") {
	case "deny":
		fmt.Fprintln(os.Stderr, "admin@100.64.0.10: Permission denied (publickey).")
		os.Exit(255)
	case "hang":
		time.Sleep(time.Hour)
	}
	var addr string
	for i, a := range args {
		if a == "-D" {
			addr = args[i+1]
		}
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(255)
	}
	for {
		c, err := l.Accept()
		if err != nil {
			os.Exit(0)
		}
		go socks5(c)
	}
}

// socks5 serves one CONNECT, no auth, the subset Go's client uses.
func socks5(c net.Conn) {
	defer c.Close()
	b := make([]byte, 262)
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return
	}
	io.ReadFull(c, b[:b[1]])
	c.Write([]byte{5, 0})
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return
	}
	var host string
	switch b[3] {
	case 1:
		io.ReadFull(c, b[:4])
		host = net.IP(b[:4]).String()
	case 3:
		io.ReadFull(c, b[:1])
		n := int(b[0])
		io.ReadFull(c, b[:n])
		host = string(b[:n])
	default:
		return
	}
	io.ReadFull(c, b[:2])
	port := binary.BigEndian.Uint16(b[:2])
	up, err := net.Dial("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go io.Copy(up, c)
	io.Copy(c, up)
}

// fake returns a Manager whose ssh is this test binary in the given mode,
// counting the processes it starts.
func fake(t *testing.T, mode string) (*Manager, *atomic.Int32, string) {
	t.Helper()
	argsFile := t.TempDir() + "/args"
	var started atomic.Int32
	m := New("unused")
	m.wait = 3 * time.Second
	m.command = func(args ...string) *exec.Cmd {
		started.Add(1)
		cmd := exec.Command(os.Args[0], append([]string{"-test.run=TestHelperProcess", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "FAKE_SSH="+mode, "FAKE_SSH_ARGS="+argsFile)
		return cmd
	}
	t.Cleanup(m.Close)
	return m, &started, argsFile
}

func backend(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "hello %s", body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func post(t *testing.T, rt http.RoundTripper, url string) (string, error) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader("pibot")) // sets GetBody
	resp, err := (&http.Client{Transport: rt, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), nil
}

func TestTunnelCarriesRequests(t *testing.T) {
	m, started, argsFile := fake(t, "ok")
	d, _ := settings.ParseSSH("admin@k3s:2222")
	srv := backend(t)
	rt := m.Transport(d)
	for range 3 {
		if got, err := post(t, rt, srv.URL); err != nil || got != "hello pibot" {
			t.Fatalf("got %q, %v", got, err)
		}
	}
	if started.Load() != 1 {
		t.Fatalf("ssh started %d times, want 1", started.Load())
	}
	args, _ := os.ReadFile(argsFile)
	for _, want := range []string{"-N -D 127.0.0.1:", "-o ExitOnForwardFailure=yes", "-o BatchMode=yes", "-p 2222 -l admin -- k3s"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	if !strings.HasSuffix(string(args), "-- k3s") {
		t.Errorf("the host must come last, after --: %q", args)
	}
}

func TestTunnelRestartsAfterSSHDies(t *testing.T) {
	m, started, _ := fake(t, "ok")
	d, _ := settings.ParseSSH("k3s")
	srv := backend(t)
	rt := m.Transport(d)
	if _, err := post(t, rt, srv.URL); err != nil {
		t.Fatal(err)
	}
	tun := m.tunnel(d)
	tun.mu.Lock()
	cmd, done := tun.cmd, tun.done
	tun.mu.Unlock()
	cmd.Process.Kill() // network drop, sleep, ...
	<-done
	if got, err := post(t, rt, srv.URL); err != nil || got != "hello pibot" {
		t.Fatalf("after ssh died: %q, %v", got, err)
	}
	if started.Load() != 2 {
		t.Fatalf("ssh started %d times, want 2", started.Load())
	}
}

func TestDeniedShowsSSHError(t *testing.T) {
	m, started, _ := fake(t, "deny")
	d, _ := settings.ParseSSH("k3s")
	err := m.Start(d)
	if err == nil || !strings.Contains(err.Error(), "ssh k3s: admin@100.64.0.10: Permission denied (publickey).") {
		t.Fatalf("err = %v", err)
	}
	if _, err := post(t, m.Transport(d), backend(t).URL); err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("request err = %v", err)
	}
	if started.Load() != 2 { // Start, then one for the request: no retry on a refusal
		t.Fatalf("ssh started %d times, want 2", started.Load())
	}
}

func TestHangTimesOutAndStops(t *testing.T) {
	m, _, _ := fake(t, "hang")
	m.wait = 500 * time.Millisecond
	d, _ := settings.ParseSSH("k3s")
	if err := m.Start(d); err == nil || !strings.Contains(err.Error(), "no tunnel after") {
		t.Fatalf("err = %v", err)
	}
	if m.tunnel(d).alive() {
		t.Fatal("a timed-out ssh must be killed")
	}
}

func TestStopAndClose(t *testing.T) {
	m, _, _ := fake(t, "ok")
	a, _ := settings.ParseSSH("k3s")
	b, _ := settings.ParseSSH("other")
	if m.Start(a) != nil || m.Start(b) != nil {
		t.Fatal("start")
	}
	m.Stop(a)
	if m.tunnel(a).alive() || !m.tunnel(b).alive() {
		t.Fatal("Stop must end only its tunnel")
	}
	m.Close()
	if m.tunnel(b).alive() {
		t.Fatal("Close must end every tunnel")
	}
}
