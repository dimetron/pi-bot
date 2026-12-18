package kagent

import (
	"context"
	"sort"
	"strings"
	"time"

	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
	"google.golang.org/protobuf/types/known/durationpb"
)

// Schedule is a kagent ScheduledRun: a cron prompt sent to an agent.
type Schedule struct {
	ID       string        `json:"id"`
	Agent    Ref           `json:"agent"`
	Name     string        `json:"name"`
	Cron     string        `json:"cron"`
	TimeZone string        `json:"timeZone"`
	Prompt   string        `json:"prompt"`
	Paused   bool          `json:"paused"`
	Timeout  time.Duration `json:"timeout"`
	NextRun  time.Time     `json:"nextRun"`
	etag     string
}

// Execution is one run of a schedule.
type Execution struct {
	ID         string    `json:"id"`
	ScheduleID string    `json:"scheduleId"`
	SessionID  string    `json:"sessionId"`
	TaskID     string    `json:"taskId"`
	State      string    `json:"state"`
	Manual     bool      `json:"manual"`
	CreatedAt  time.Time `json:"createdAt"`
	FinishedAt time.Time `json:"finishedAt"`
	Failure    string    `json:"failure,omitempty"`
}

// Done reports whether the execution reached a terminal state.
func (e Execution) Done() bool {
	return e.State == "SUCCEEDED" || e.State == "FAILED" || e.State == "TIMED_OUT"
}

func scheduleOf(s *apiv1.ScheduledRun) Schedule {
	cfg := s.GetConfig()
	out := Schedule{
		ID: s.GetId(), Agent: refOf(s.GetAgent()), Name: cfg.GetName(), Cron: cfg.GetSchedule(),
		TimeZone: cfg.GetTimeZone(), Prompt: cfg.GetPrompt(), Paused: cfg.GetPaused(),
		Timeout: cfg.GetExecutionTimeout().AsDuration(), etag: s.GetEtag(),
	}
	if s.GetNextExecutionTime() != nil {
		out.NextRun = s.GetNextExecutionTime().AsTime()
	}
	return out
}

func (s Schedule) config() *apiv1.ScheduledRunConfig {
	cfg := &apiv1.ScheduledRunConfig{Name: s.Name, Schedule: s.Cron, TimeZone: s.TimeZone, Prompt: s.Prompt, Paused: s.Paused}
	if s.Timeout > 0 {
		cfg.ExecutionTimeout = durationpb.New(s.Timeout)
	}
	return cfg
}

func executionOf(e *apiv1.ScheduledRunExecution) Execution {
	out := Execution{
		ID: e.GetId(), ScheduleID: e.GetScheduledRunId(), SessionID: e.GetSessionId(), TaskID: e.GetTaskId(),
		State:     strings.TrimPrefix(e.GetState().String(), "SCHEDULED_RUN_EXECUTION_STATE_"),
		Manual:    e.GetManualRequestId() != "",
		CreatedAt: e.GetCreatedAt().AsTime(), Failure: e.GetFailureReason(),
	}
	if e.GetCompletedAt() != nil {
		out.FinishedAt = e.GetCompletedAt().AsTime()
	}
	return out
}

// Schedules lists all scheduled runs.
func (c *Client) Schedules(ctx context.Context) ([]Schedule, error) {
	var out []Schedule
	err := paginate(func(token string) (string, error) {
		resp, err := unary(ctx, c, scheduleSvc+"ListScheduledRuns", &apiv1.ListScheduledRunsRequest{Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token}}, &apiv1.ListScheduledRunsResponse{})
		for _, s := range resp.GetScheduledRuns() {
			if s.GetDeletedAt() == nil {
				out = append(out, scheduleOf(s))
			}
		}
		return resp.GetPage().GetNextPageToken(), err
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Agent != out[j].Agent {
			return out[i].Agent.Name < out[j].Agent.Name
		}
		return out[i].Name < out[j].Name
	})
	return out, err
}

// CreateSchedule adds a scheduled run. requestID makes retries idempotent.
func (c *Client) CreateSchedule(ctx context.Context, s Schedule, requestID string) (Schedule, error) {
	resp, err := unary(ctx, c, scheduleSvc+"CreateScheduledRun", &apiv1.CreateScheduledRunRequest{Agent: s.Agent.pb(), RequestId: requestID, Config: s.config()}, &apiv1.CreateScheduledRunResponse{})
	return scheduleOf(resp.GetScheduledRun()), err
}

// UpdateSchedule replaces the config of an existing run, guarded by its etag.
func (c *Client) UpdateSchedule(ctx context.Context, s Schedule) (Schedule, error) {
	resp, err := unary(ctx, c, scheduleSvc+"UpdateScheduledRun", &apiv1.UpdateScheduledRunRequest{ScheduledRunId: s.ID, Etag: s.etag, Config: s.config()}, &apiv1.UpdateScheduledRunResponse{})
	return scheduleOf(resp.GetScheduledRun()), err
}

// SetPaused pauses or resumes a schedule.
func (c *Client) SetPaused(ctx context.Context, id string, paused bool) (Schedule, error) {
	resp, err := unary(ctx, c, scheduleSvc+"GetScheduledRun", &apiv1.GetScheduledRunRequest{ScheduledRunId: id}, &apiv1.GetScheduledRunResponse{})
	if err != nil {
		return Schedule{}, err
	}
	s := scheduleOf(resp.GetScheduledRun())
	s.Paused = paused
	return c.UpdateSchedule(ctx, s)
}

// Trigger runs a schedule now.
func (c *Client) Trigger(ctx context.Context, id, requestID string) (Execution, error) {
	resp, err := unary(ctx, c, scheduleSvc+"TriggerScheduledRun", &apiv1.TriggerScheduledRunRequest{ScheduledRunId: id, RequestId: requestID}, &apiv1.TriggerScheduledRunResponse{})
	return executionOf(resp.GetExecution()), err
}

// Executions lists a schedule's runs, newest first, up to limit.
func (c *Client) Executions(ctx context.Context, scheduleID string, limit int) ([]Execution, error) {
	var out []Execution
	err := paginate(func(token string) (string, error) {
		resp, err := unary(ctx, c, scheduleSvc+"ListScheduledRunExecutions", &apiv1.ListScheduledRunExecutionsRequest{ScheduledRunId: scheduleID, Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token}}, &apiv1.ListScheduledRunExecutionsResponse{})
		for _, e := range resp.GetExecutions() {
			out = append(out, executionOf(e))
		}
		if limit > 0 && len(out) >= limit {
			return "", err
		}
		return resp.GetPage().GetNextPageToken(), err
	})
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, err
}
