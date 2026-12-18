// Command grokbot-export writes a Grok Bot account's full server-side history
// to a folder: every session, every routine with its verbatim prompt, skills,
// files and memories.
//
//	grokbot-export -out backup/grokbot-<date>
//	grokbot-export -list
//	grokbot-export -out <dir> -agent "Chief of Staff"
//
// It reads the desktop app's access token from the macOS Keychain item
// "Grok Bot Safe Storage", so the app must have been signed in on this Mac. The
// token is never printed or written.
//
// Unlike scripts/grok-bot-backup, which reads the app's local cache, this pages
// the whole history and reads the routines the app never caches.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/dimetron/pi-bot/internal/grokbot"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "grokbot-export:", err)
		os.Exit(1)
	}
}

func run() error {
	var (
		out        = flag.String("out", "", "output folder (required unless -list)")
		agentName  = flag.String("agent", "", "export only the named bot")
		list       = flag.Bool("list", false, "list bots and routine counts, write nothing")
		appDir     = flag.String("app-dir", "", "Grok Bot app support dir (default ~/Library/Application Support/Grok Bot)")
		timeZone   = flag.String("tz", "Europe/Prague", "time zone passed to the routines API")
		pageSize   = flag.Int("page-size", 100, "transcript page size, the server caps it at 100")
		skipShared = flag.Bool("skip-shared", false, "skip account-wide skills, memories and templates")
		verbose    = flag.Bool("v", false, "log each bot as it is exported")
	)
	flag.Parse()

	if !*list && *out == "" {
		return errors.New("-out is required (or use -list)")
	}
	if *agentName != "" && *list {
		return errors.New("-agent and -list are mutually exclusive")
	}

	dir, err := appDirOr(*appDir)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client, account, err := grokbot.Opening(ctx, dir)
	if err != nil {
		return err
	}
	fmt.Printf("account: %s", account.Email)
	if account.Name != "" {
		fmt.Printf(" (%s)", account.Name)
	}
	fmt.Println()
	if !account.Expiry.IsZero() {
		fmt.Printf("token expires: %s\n", account.Expiry.Format("2006-01-02 15:04"))
		if time.Now().After(account.Expiry) {
			fmt.Println("warning: the token has expired; open Grok Bot to refresh it")
		}
	}

	if *list {
		return listBots(ctx, client, *timeZone)
	}

	opts := grokbot.ExportOptions{
		TimeZone:   *timeZone,
		SkipShared: *skipShared,
		PageSize:   *pageSize,
		OnlyAgent:  *agentName,
	}

	start := time.Now()
	summary, err := client.Export(ctx, *out, opts)
	if err != nil {
		return err
	}

	fmt.Printf("\n%-34s %8s %9s %9s\n", "BOT", "ENTRIES", "SESSIONS", "ROUTINES")
	for _, b := range summary.Bots {
		if *verbose || *agentName != "" {
			fmt.Printf("%-34.34s %8d %9d %9d\n", b.Name, b.Entries, b.Sessions, b.Routines)
		}
	}
	fmt.Printf("\n%d bots, %d entries, %d sessions, %d routines, %d files, %d account skills → %s (%s)\n",
		len(summary.Bots), summary.Entries, summary.Sessions, summary.Routines,
		summary.Files, summary.Skills, *out, time.Since(start).Round(time.Second))
	return nil
}

func listBots(ctx context.Context, c *grokbot.Client, tz string) error {
	agents, err := c.Agents(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("\n%-34s %8s %9s  %s\n", "BOT", "ROUTINES", "PROMPTS", "UUID")
	for _, a := range agents {
		routines, err := c.Routines(ctx, a.UUID(), tz)
		if err != nil {
			return err
		}
		withPrompt := 0
		for _, r := range routines {
			if rec, err := r.ParsedRecord(); err == nil && rec.Prompt != "" {
				withPrompt++
			}
		}
		fmt.Printf("%-34.34s %8d %9d  %s\n", a.Name, len(routines), withPrompt, a.UUID())
	}
	fmt.Printf("\n%d bots\n", len(agents))
	return nil
}

// appDirOr resolves the app's support folder.
func appDirOr(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Library", "Application Support", "Grok Bot")
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("find Grok Bot app data: %w", err)
	}
	return dir, nil
}
