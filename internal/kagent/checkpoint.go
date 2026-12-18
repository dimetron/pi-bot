package kagent

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	a2apb "github.com/a2aproject/a2a-go/v2/a2apb/v1"
	apiv1 "github.com/kagent-dev/kagent/go/api/gen/kagent/api/v1"
)

const checkpointSvc = "kagent.api.v1.CheckpointService/"

// SessionInfo is a chat's Substrate actor.
type SessionInfo struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"` // CREATING, READY, SUSPENDED, FAILED, DELETING, DELETED
	// Actor is the Substrate actor (sandbox) behind the chat, "session-<id>",
	// taken from the session's A2A authority.
	Actor     string    `json:"actor"`
	Revision  string    `json:"revision"`
	CreatedAt time.Time `json:"createdAt"`
}

// Checkpoint is a saved point in a chat: its transcript up to a task plus
// the actor's snapshot. A fork starts a new chat from it.
type Checkpoint struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	HeadTaskID string    `json:"headTaskId"`
	State      string    `json:"state"` // CREATING, READY, FAILED, DELETING
	CreatedAt  time.Time `json:"createdAt"`
	Failure    string    `json:"failure,omitempty"`
}

// SessionInfo returns the session's runtime state and actor.
func (c *Client) SessionInfo(ctx context.Context, id string) (SessionInfo, error) {
	var out apiv1.GetSessionResponse
	if err := c.rpc().Unary(ctx, sessionSvc+"GetSession", &apiv1.GetSessionRequest{SessionId: id}, &out); err != nil {
		return SessionInfo{}, err
	}
	s := out.GetSession()
	actor, _, _ := strings.Cut(s.GetA2AAuthority(), ".")
	return SessionInfo{
		ID: s.GetId(), Name: s.GetName(), Actor: actor, Revision: s.GetPreparedRevision(),
		State:     strings.TrimPrefix(s.GetState().String(), "RUNTIME_STATE_"),
		CreatedAt: s.GetCreatedAt().AsTime(),
	}, nil
}

// SessionState returns the session's Substrate runtime state.
func (c *Client) SessionState(ctx context.Context, id string) (string, error) {
	info, err := c.SessionInfo(ctx, id)
	return info.State, err
}

func checkpointOf(cp *apiv1.Checkpoint) Checkpoint {
	return Checkpoint{
		ID: cp.GetId(), Name: cp.GetName(), HeadTaskID: cp.GetHeadTaskId(),
		State:     strings.TrimPrefix(cp.GetState().String(), "CHECKPOINT_STATE_"),
		CreatedAt: cp.GetCreatedAt().AsTime(), Failure: cp.GetFailure().GetMessage(),
	}
}

// Checkpoints lists a session's checkpoints, newest first.
func (c *Client) Checkpoints(ctx context.Context, sessionID string) ([]Checkpoint, error) {
	var cps []Checkpoint
	err := paginate(func(token string) (string, error) {
		var out apiv1.ListCheckpointsResponse
		err := c.rpc().Unary(ctx, checkpointSvc+"ListCheckpoints", &apiv1.ListCheckpointsRequest{
			SessionId: sessionID, Page: &apiv1.PageRequest{Limit: pageLimit, PageToken: token},
		}, &out)
		for _, cp := range out.GetCheckpoints() {
			cps = append(cps, checkpointOf(cp))
		}
		return out.GetPage().GetNextPageToken(), err
	})
	sort.Slice(cps, func(i, j int) bool { return cps[i].CreatedAt.After(cps[j].CreatedAt) })
	return cps, err
}

// headTask is the session's most recent task. CreateCheckpoint requires it,
// so a checkpoint can't silently miss a turn that finished in between.
func (c *Client) headTask(ctx context.Context, agent Ref, sessionID string) (string, error) {
	var head *a2apb.Task
	size := int32(pageLimit)
	err := paginate(func(token string) (string, error) {
		var out a2apb.ListTasksResponse
		err := c.rpc().Unary(hitl(ctx), a2aSvc+"ListTasks", &a2apb.ListTasksRequest{
			Tenant: agent.Tenant(), ContextId: sessionID, PageSize: &size, PageToken: token,
		}, &out)
		for _, t := range out.GetTasks() {
			if head == nil || t.GetStatus().GetTimestamp().AsTime().After(head.GetStatus().GetTimestamp().AsTime()) {
				head = t
			}
		}
		return out.GetNextPageToken(), err
	})
	if err != nil {
		return "", err
	}
	if head == nil {
		return "", errors.New("this chat has no messages yet: nothing to checkpoint")
	}
	return head.GetId(), nil
}

// CreateCheckpoint saves the session at its latest task.
func (c *Client) CreateCheckpoint(ctx context.Context, agent Ref, sessionID, requestID string) (Checkpoint, error) {
	head, err := c.headTask(ctx, agent, sessionID)
	if err != nil {
		return Checkpoint{}, err
	}
	var out apiv1.CreateCheckpointResponse
	err = c.rpc().Unary(ctx, checkpointSvc+"CreateCheckpoint", &apiv1.CreateCheckpointRequest{
		SessionId: sessionID, RequestId: requestID, ExpectedHeadTaskId: head,
	}, &out)
	return checkpointOf(out.GetCheckpoint()), err
}

// WaitCheckpoint polls until the checkpoint is no longer CREATING.
func (c *Client) WaitCheckpoint(ctx context.Context, id string) (Checkpoint, error) {
	for {
		var out apiv1.GetCheckpointResponse
		if err := c.rpc().Unary(ctx, checkpointSvc+"GetCheckpoint", &apiv1.GetCheckpointRequest{CheckpointId: id}, &out); err != nil {
			return Checkpoint{}, err
		}
		cp := checkpointOf(out.GetCheckpoint())
		if cp.State != "CREATING" {
			return cp, nil
		}
		select {
		case <-ctx.Done():
			return cp, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// ForkSession starts a new session from a checkpoint and returns its id.
func (c *Client) ForkSession(ctx context.Context, checkpointID, requestID string) (string, error) {
	var out apiv1.ForkSessionResponse
	err := c.rpc().Unary(ctx, checkpointSvc+"ForkSession", &apiv1.ForkSessionRequest{CheckpointId: checkpointID, RequestId: requestID}, &out)
	return out.GetSession().GetId(), err
}

// RenameSession sets a session's display name.
func (c *Client) RenameSession(ctx context.Context, id, name string) error {
	return c.rpc().Unary(ctx, sessionSvc+"UpdateSessionName", &apiv1.UpdateSessionNameRequest{SessionId: id, Name: name}, &apiv1.UpdateSessionNameResponse{})
}
