// pibot-bg moves pi-bot's kagent between blue/green clusters (spec 107).
//
//	pibot-bg secrets-copy -from k3s:kind-kagent -to kind-pibot-local [-certs]
//	pibot-bg db-move      -from k3s:kind-kagent -to k3s:kind-kagent-green
//	pibot-bg schedules    -url <kagent> save|pause|resume [-file active-schedules.json]
//	pibot-bg wait-ingress -on k3s:kind-kagent-green kagent kagent-api agent-computer argocd
//	pibot-bg memory       -ssh k3s
//	pibot-bg cutover      -blue k3s:kind-kagent -green k3s:kind-kagent-green -blue-url … -green-url …
//
// A target is a kube context, prefixed by an ssh host when kubectl runs
// there. Secret values never reach the terminal or a file.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/bluegreen"
	"github.com/dimetron/pi-bot/internal/kagent"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		log.Fatal("usage: pibot-bg secrets-copy|db-move|schedules|wait-ingress|memory|cutover [flags]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	k := bluegreen.Kube{R: bluegreen.Exec{}}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	var err error
	switch cmd {
	case "secrets-copy":
		from, to := fs.String("from", "", "source target"), fs.String("to", "", "destination target")
		certs := fs.Bool("certs", false, "also copy the Tailscale TLS Secrets for the shared names")
		fs.Parse(args)
		refs := bluegreen.Secrets
		if *certs {
			refs = append(refs, bluegreen.CertSecrets...)
		}
		err = bluegreen.CopySecrets(ctx, k, target(*from), target(*to), refs, os.Stdout)
	case "db-move":
		from, to := fs.String("from", "", "source target"), fs.String("to", "", "destination target")
		fs.Parse(args)
		err = bluegreen.MoveDB(ctx, k, target(*from), target(*to), os.Stdout)
	case "schedules":
		url := fs.String("url", "", "kagent UI origin of the cluster")
		file := fs.String("file", "active-schedules.json", "where save writes and resume reads")
		fs.Parse(args)
		api := kagent.New(*url, os.Getenv("KAGENT_TOKEN"))
		switch fs.Arg(0) {
		case "save":
			var keys []bluegreen.ScheduleKey
			keys, err = bluegreen.SaveActive(ctx, api, *file)
			fmt.Printf("saved %d active schedules to %s\n", len(keys), *file)
		case "pause":
			err = bluegreen.PauseAll(ctx, api, os.Stdout)
		case "resume":
			err = bluegreen.Resume(ctx, api, *file, os.Stdout)
		default:
			log.Fatal("schedules: save, pause or resume")
		}
	case "wait-ingress":
		on := fs.String("on", "", "target")
		timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait")
		fs.Parse(args)
		err = bluegreen.WaitAdvertising(ctx, k, target(*on), fs.Args(), 5*time.Second, *timeout)
	case "memory":
		host := fs.String("ssh", "k3s", "ssh host")
		fs.Parse(args)
		var free int
		free, err = bluegreen.CheckMemory(ctx, bluegreen.Exec{}, *host)
		fmt.Printf("%s: %d MiB available\n", *host, free)
	case "cutover":
		err = cutover(ctx, k, fs, args)
	default:
		log.Fatalf("unknown command %q", cmd)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func target(s string) bluegreen.Target {
	t, err := bluegreen.ParseTarget(s)
	if err != nil {
		log.Fatal(err)
	}
	return t
}

// cutover runs design §3: each step is printed and confirmed, and the two
// git commits that flip `live` are left to the user.
func cutover(ctx context.Context, k bluegreen.Kube, fs *flag.FlagSet, args []string) error {
	blue, green := fs.String("blue", "", "live target"), fs.String("green", "", "idle target")
	blueURL, greenURL := fs.String("blue-url", "", "live kagent origin"), fs.String("green-url", "", "idle kagent origin (its -<slot> name)")
	greenSlot := fs.String("green-slot", "green", "slot name of the idle cluster")
	host := fs.String("ssh", "k3s", "host to check memory on")
	file := fs.String("file", "active-schedules.json", "saved schedule set")
	names := fs.String("names", "kagent,kagent-api,agent-computer,argocd", "shared tailnet names")
	fs.Parse(args)
	from, to := target(*blue), target(*green)
	tok := os.Getenv("KAGENT_TOKEN")
	blueAPI, greenAPI := kagent.New(*blueURL, tok), kagent.New(*greenURL, tok)
	in := bufio.NewReader(os.Stdin)
	step := func(n int, what string, run func() error) error {
		fmt.Printf("\n[%d] %s\n    continue? [y/N] ", n, what)
		line, _ := in.ReadString('\n')
		if strings.TrimSpace(strings.ToLower(line)) != "y" {
			return fmt.Errorf("stopped before step %d", n)
		}
		if err := run(); err != nil {
			return fmt.Errorf("step %d: %w", n, err)
		}
		return nil
	}
	steps := []struct {
		what string
		run  func() error
	}{
		{"check memory on " + *host, func() error {
			free, err := bluegreen.CheckMemory(ctx, bluegreen.Exec{}, *host)
			fmt.Printf("    %d MiB available\n", free)
			return err
		}},
		{"save the active schedules on blue to " + *file + ", then pause them", func() error {
			keys, err := bluegreen.SaveActive(ctx, blueAPI, *file)
			if err != nil {
				return err
			}
			fmt.Printf("    saved %d\n", len(keys))
			return bluegreen.PauseAll(ctx, blueAPI, os.Stdout)
		}},
		{"copy Secrets (with the TLS certs) blue -> green", func() error {
			return bluegreen.CopySecrets(ctx, k, from, to, append(bluegreen.Secrets, bluegreen.CertSecrets...), os.Stdout)
		}},
		{"move the kagent database blue -> green", func() error { return bluegreen.MoveDB(ctx, k, from, to, os.Stdout) }},
		{"make sure no schedule runs on green yet", func() error { return bluegreen.PauseAll(ctx, greenAPI, os.Stdout) }},
		{"now set `live: true` in deploy/argocd/clusters/" + *greenSlot + "/slot.yaml, commit and push; then wait for green to advertise " + *names, func() error {
			return bluegreen.WaitAdvertising(ctx, k, to, strings.Split(*names, ","), 5*time.Second, 5*time.Minute)
		}},
		{"now set `live: false` for blue, commit and push (clients fail over to green); then resume the saved schedules on green", func() error {
			return bluegreen.Resume(ctx, greenAPI, *file, os.Stdout)
		}},
	}
	for i, s := range steps {
		if err := step(i+1, s.what, s.run); err != nil {
			return err
		}
	}
	fmt.Println("\ndone. Smoke test: pibot-probe -ask chief-of-staff on the live name.")
	return nil
}
