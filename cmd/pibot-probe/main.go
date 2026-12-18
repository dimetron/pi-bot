// Command pibot-probe checks read-only connectivity to the kagent API.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/dimetron/pi-bot/internal/chat"
	"github.com/dimetron/pi-bot/internal/kagent"
)

func main() {
	url := flag.String("url", kagent.DefaultURL, "kagent UI origin (gRPC-Web under /api)")
	ask := flag.String("ask", "", "agent name to send -text to (smoke test; creates a session)")
	text := flag.String("text", "Reply with one short sentence: who are you?", "message for -ask")
	trace := flag.Bool("trace", false, "with -ask, print every stream event (kind, part, append, size, time)")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	c := kagent.New(*url, "")
	if *ask != "" {
		smoke(ctx, c, kagent.Ref{Namespace: "kagent", Name: *ask}, *text, *trace)
		return
	}
	user, err := c.User(ctx)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("user:", user)
	agents, err := c.Agents(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, a := range agents {
		fmt.Printf("agent %-16s ready=%-5v harness=%-14s %s\n", a.Ref.Name, a.Ready, a.Harness, a.Description)
	}
	scheds, err := c.Schedules(ctx)
	if err != nil {
		log.Fatal(err)
	}
	for _, s := range scheds {
		ex, err := c.Executions(ctx, s.ID, 3)
		fmt.Printf("schedule %q agent=%s cron=%q tz=%s paused=%v next=%s runs=%d err=%v\n", s.Name, s.Agent.Name, s.Cron, s.TimeZone, s.Paused, s.NextRun.Local().Format(time.DateTime), len(ex), err)
		for _, e := range ex {
			fmt.Printf("  run %s %s session=%s\n", e.CreatedAt.Local().Format(time.DateTime), e.State, e.SessionID)
		}
	}
	if len(agents) > 0 {
		ss, err := c.Sessions(ctx, agents[0].Ref)
		fmt.Printf("sessions for %s: %d err=%v\n", agents[0].Ref.Name, len(ss), err)
		if len(ss) > 0 {
			h, err := c.History(ctx, agents[0].Ref, ss[0].ID)
			fmt.Printf("history of %s: %d messages err=%v\n", ss[0].ID, len(h), err)
		}
	}
}

// smoke sends one message in a new session and prints the streamed reply.
func smoke(ctx context.Context, c *kagent.Client, agent kagent.Ref, text string, trace bool) {
	id := fmt.Sprintf("probe-%d", time.Now().UnixNano())
	session, err := c.CreateSession(ctx, agent, id, chat.Title(text))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("session:", session)
	start := time.Now()
	parts := map[string]string{}
	for ev, err := range c.Send(ctx, agent, session, id, text) {
		if err != nil {
			log.Fatal(err)
		}
		if trace {
			fmt.Printf("%7s %-14s part=%s append=%t len=%d author=%q\n", time.Since(start).Round(time.Millisecond), ev.Kind, ev.PartID, ev.Append, len(ev.Text), ev.Author)
		}
		switch ev.Kind {
		case "delta":
			if ev.Append {
				parts[ev.PartID] += ev.Text
			} else {
				parts[ev.PartID] = ev.Text
			}
		case "status", "failed", "input-required":
			fmt.Printf("[%s] %s\n", ev.Kind, ev.Text)
		}
	}
	for _, p := range parts {
		fmt.Println("reply:", p)
	}
	fmt.Println("took:", time.Since(start).Round(time.Millisecond))
}
