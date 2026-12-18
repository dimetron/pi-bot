package bluegreen

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/dimetron/pi-bot/internal/kagent"
)

// ScheduleAPI is the part of the kagent client the cutover uses.
type ScheduleAPI interface {
	Schedules(ctx context.Context) ([]kagent.Schedule, error)
	SetPaused(ctx context.Context, id string, paused bool) (kagent.Schedule, error)
}

// ScheduleKey identifies a schedule across clusters: the ids survive a
// database move, but agent and name are what the roster keys on.
type ScheduleKey struct {
	Agent string `json:"agent"` // namespace/name
	Name  string `json:"name"`
}

func keyOf(s kagent.Schedule) ScheduleKey {
	return ScheduleKey{Agent: s.Agent.Namespace + "/" + s.Agent.Name, Name: s.Name}
}

// SaveActive writes the schedules that are running now to path, so the
// same set can be resumed on the other side.
func SaveActive(ctx context.Context, api ScheduleAPI, path string) ([]ScheduleKey, error) {
	all, err := api.Schedules(ctx)
	if err != nil {
		return nil, err
	}
	var active []ScheduleKey
	for _, s := range all {
		if !s.Paused {
			active = append(active, keyOf(s))
		}
	}
	sort.Slice(active, func(i, j int) bool {
		return active[i].Agent+active[i].Name < active[j].Agent+active[j].Name
	})
	b, err := json.MarshalIndent(active, "", "  ")
	if err != nil {
		return nil, err
	}
	return active, os.WriteFile(path, append(b, '\n'), 0o600)
}

// PauseAll pauses every schedule that is running.
func PauseAll(ctx context.Context, api ScheduleAPI, log io.Writer) error {
	all, err := api.Schedules(ctx)
	if err != nil {
		return err
	}
	for _, s := range all {
		if s.Paused {
			continue
		}
		if _, err := api.SetPaused(ctx, s.ID, true); err != nil {
			return fmt.Errorf("pausing %v: %w", keyOf(s), err)
		}
		fmt.Fprintf(log, "paused %s %s\n", keyOf(s).Agent, s.Name)
	}
	return nil
}

// Resume resumes exactly the schedules listed in path and nothing else.
// A listed schedule that doesn't exist is an error, reported at the end.
func Resume(ctx context.Context, api ScheduleAPI, path string, log io.Writer) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var want []ScheduleKey
	if err := json.Unmarshal(b, &want); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	all, err := api.Schedules(ctx)
	if err != nil {
		return err
	}
	byKey := map[ScheduleKey]kagent.Schedule{}
	for _, s := range all {
		byKey[keyOf(s)] = s
	}
	var missing []ScheduleKey
	for _, k := range want {
		s, ok := byKey[k]
		if !ok {
			missing = append(missing, k)
			continue
		}
		if !s.Paused {
			continue
		}
		if _, err := api.SetPaused(ctx, s.ID, false); err != nil {
			return fmt.Errorf("resuming %v: %w", k, err)
		}
		fmt.Fprintf(log, "resumed %s %s\n", k.Agent, k.Name)
	}
	if len(missing) > 0 {
		return fmt.Errorf("not found, left alone: %v", missing)
	}
	return nil
}
