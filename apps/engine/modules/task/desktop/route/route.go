// Package route serves the approval of the Codex Task route, and its end, over the
// engine's pipe. What an approval proves is the service's; this only reads the
// request, spends its operation ID and says what became of it.
package route

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// codeRepeated answers an operation ID already spent: what that operation did is
// not known here.
const codeRepeated = "computer_authority_repeated"

// Owner approves the one route and forgets it.
type Owner interface {
	Approve(context.Context, app.ApproveCommand) (*app.ApproveResult, error)
	Revoke(context.Context, app.RevokeCommand) (*app.RevokeResult, error)
}

// Calls are the two methods.
type Calls struct {
	Routes Owner
	// Claim spends an effect's operation ID before the effect.
	Claim func(string) error
	// Commanded is told as a change begins, and as it was answered.
	Commanded func(ctx context.Context, answered bool)
}

// Methods run beside the other calls: an approval asks Codex for up to half a
// minute.
func (c Calls) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"task.codex.route.approve": effect(c, "TaskCodexRouteApprove", c.approve),
		"task.codex.route.revoke":  effect(c, "Empty", c.revoke),
	}
}

func effect[In any](c Calls, shape string, run func(context.Context, In) (wire.TaskCodexRouteAnswer, error)) envelope.Method {
	return envelope.Method{Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		var body In
		if request.OperationID == "" || envelope.DecodeBody(request, shape, &body) != nil {
			return envelope.InvalidRequest()
		}
		switch err := c.Claim(request.OperationID); {
		case errors.Is(err, fence.ErrReused):
			return &envelope.Outcome{Status: "unknown", Code: codeRepeated}, nil
		case err != nil:
			return envelope.InvalidRequest()
		}
		c.Commanded(ctx, false)
		defer c.Commanded(ctx, true)
		answer, err := run(ctx, body)
		return envelope.ShapedResult("TaskCodexRouteAnswer", answer, err)
	}}
}

func (c Calls) approve(ctx context.Context, body wire.TaskCodexRouteApprove) (wire.TaskCodexRouteAnswer, error) {
	result, err := c.Routes.Approve(ctx, app.ApproveCommand{Choice: codex.Choice{WorkspaceID: body.WorkspaceId, ProjectID: value(body.ProjectId),
		ThreadID: value(body.ThreadId), TurnID: value(body.TurnId), Sandbox: body.Sandbox}})
	if err != nil {
		return wire.TaskCodexRouteAnswer{}, err
	}
	answer := said(result.Outcome)
	if result.Status == app.Done {
		expires := strconv.FormatInt(result.ExpiresAt.UnixMilli(), 10)
		answer.ProjectId, answer.ProjectRoot, answer.ExpiresAtMillis = &result.ProjectID, &result.ProjectRoot, &expires
	}
	return answer, nil
}

func (c Calls) revoke(ctx context.Context, _ wire.Empty) (wire.TaskCodexRouteAnswer, error) {
	result, err := c.Routes.Revoke(ctx, app.RevokeCommand{})
	if err != nil {
		return wire.TaskCodexRouteAnswer{}, err
	}
	return said(result.Outcome), nil
}

var names = map[app.Status]string{app.Done: "done", app.Refused: "refused", app.Unknown: "unknown"}

func said(outcome app.Outcome) wire.TaskCodexRouteAnswer {
	return wire.TaskCodexRouteAnswer{Status: names[outcome.Status], Code: optional(outcome.Code), Detail: optional(outcome.Detail)}
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}
