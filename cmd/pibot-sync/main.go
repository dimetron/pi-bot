// Command pibot-sync reconciles deploy/roster.yaml with kagent through its API:
// AgentTemplates, Agents and ScheduledRuns. It prints the plan and changes
// nothing unless -apply is given.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/dimetron/pi-bot/internal/kagent"
	"github.com/dimetron/pi-bot/internal/roster"
)

func main() {
	var (
		file  = flag.String("roster", "deploy/roster.yaml", "roster file (see examples/roster.yaml)")
		url   = flag.String("url", kagent.DefaultURL, "kagent UI origin (gRPC-Web under /api)")
		only  = flag.String("only", "", "comma-separated slugs to sync (default all)")
		apply = flag.Bool("apply", false, "apply the plan (default: dry run)")
	)
	flag.Parse()

	r, err := roster.Load(*file)
	if err != nil {
		log.Fatal(err)
	}
	filter := map[string]bool{}
	for _, s := range strings.Split(*only, ",") {
		if s = strings.TrimSpace(s); s != "" {
			filter[s] = true
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client := kagent.New(*url, os.Getenv("KAGENT_TOKEN"))
	plan, err := roster.Plan(ctx, client, r, roster.DefaultSettings, filter)
	if err != nil {
		log.Fatal(err)
	}
	counts := map[string]int{}
	for _, a := range plan {
		counts[a.Kind]++
		fmt.Println(a)
	}
	fmt.Printf("\nplan: %d create, %d update, %d unchanged, %d skip\n", counts["create"], counts["update"], counts["unchanged"], counts["skip"])
	if !*apply {
		fmt.Println("dry run: re-run with -apply to make these changes")
		return
	}
	if err := roster.Apply(ctx, plan, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
