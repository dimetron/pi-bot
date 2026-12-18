// Package bluegreen moves pi-bot's kagent between two clusters (spec 107):
// it copies Secrets, moves the kagent database, pauses and resumes
// schedules, and waits for tailnet names. Every cluster call goes through
// kubectl, locally or over ssh, behind a Runner so tests run without one.
package bluegreen

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// Runner runs one command. stdin may be nil; stdout receives the output.
type Runner interface {
	Run(ctx context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error
}

// Exec runs commands on this machine. A failure carries the last lines of
// stderr; kubectl doesn't print Secret values there.
type Exec struct{}

func (Exec) Run(ctx context.Context, stdin io.Reader, stdout io.Writer, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 500 {
			msg = "…" + msg[len(msg)-500:]
		}
		return fmt.Errorf("%s %s: %w: %s", name, firstArgs(args), err, msg)
	}
	return nil
}

func firstArgs(args []string) string {
	if len(args) > 4 {
		args = args[:4]
	}
	return strings.Join(args, " ")
}

// Target is a kube context, reached over ssh when SSH is set:
// "kind-pibot-local" or "k3s:kind-kagent".
type Target struct {
	SSH     string
	Context string
}

func ParseTarget(s string) (Target, error) {
	host, ctx, found := strings.Cut(s, ":")
	if !found {
		host, ctx = "", s
	}
	if ctx == "" {
		return Target{}, fmt.Errorf("target %q has no kube context", s)
	}
	return Target{SSH: host, Context: ctx}, nil
}

func (t Target) String() string {
	if t.SSH == "" {
		return t.Context
	}
	return t.SSH + ":" + t.Context
}

// command returns the program and arguments that run kubectl on t.
func (t Target) command(args ...string) (string, []string) {
	full := append([]string{"--context", t.Context}, args...)
	if t.SSH == "" {
		return "kubectl", full
	}
	return "ssh", []string{t.SSH, shellJoin(append([]string{"kubectl"}, full...))}
}

// Kube runs kubectl against targets.
type Kube struct{ R Runner }

func (k Kube) Run(ctx context.Context, t Target, stdin io.Reader, stdout io.Writer, args ...string) error {
	name, full := t.command(args...)
	return k.R.Run(ctx, stdin, stdout, name, full...)
}

// Output runs kubectl and returns its stdout.
func (k Kube) Output(ctx context.Context, t Target, args ...string) ([]byte, error) {
	var out bytes.Buffer
	err := k.Run(ctx, t, nil, &out, args...)
	return out.Bytes(), err
}

// shellJoin quotes words for the remote shell ssh hands the command to.
func shellJoin(words []string) string {
	q := make([]string, len(words))
	for i, w := range words {
		if w != "" && strings.Trim(w, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:,@") == "" {
			q[i] = w
			continue
		}
		q[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
	}
	return strings.Join(q, " ")
}
