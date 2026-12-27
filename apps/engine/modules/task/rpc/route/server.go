// Package route is the typed inbound adapter of the approval of the Codex Task
// route, and of its end. What an approval proves is the service's; this only maps
// the request and says what became of it.
package route

import (
	"context"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/gen/task/v1/taskv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// codeRepeated answers an operation ID already spent: what that operation did is
// not known here.
const codeRepeated = "computer_authority_repeated"

// Owner approves the one route and forgets it.
type Owner interface {
	Approve(context.Context, app.ApproveCommand) (*app.ApproveResult, error)
	Revoke(context.Context, app.RevokeCommand) (*app.RevokeResult, error)
}

// Server holds the one owner of the route.
type Server struct{ routes Owner }

// New returns the server over routes.
func New(routes Owner) *Server { return &Server{routes} }

// Register puts the methods on server. That publishes none: boot lists the
// procedures it opens.
func (s *Server) Register(server *connect.Server) {
	taskv1connect.RegisterRouteServiceHandler(server, s)
}

// Methods are the desktop methods of the opened ones. claim spends an effect's
// operation ID before the effect. They run beside the other calls: an approval
// asks Codex for up to half a minute.
func Methods(opened map[string]rpc.Method, claim func(string) error) map[string]envelope.Method {
	return invocation.Opened(opened, map[string]invocation.Served{
		"task.codex.route.approve": approving.Once(claim, codeRepeated, unanswered).Beside(),
		"task.codex.route.revoke":  revoking.Once(claim, codeRepeated, unanswered).Beside(),
	})
}

// unanswered passes every failure on: what the call did is then not known.
func unanswered(err error) (*envelope.Outcome, error) { return nil, err }

func ended[Body any](*Body) error { return context.Canceled }

var names = map[app.Status]string{app.Done: "done", app.Refused: "refused", app.Unknown: "unknown"}

func said(outcome app.Outcome) *taskv1.CodexRouteAnswer {
	return &taskv1.CodexRouteAnswer{Status: names[outcome.Status], Code: optional(outcome.Code), Detail: optional(outcome.Detail)}
}

// shown is an answer as the wire spells it.
func shown(out *taskv1.CodexRouteAnswer) (any, error) {
	answer := wire.TaskCodexRouteAnswer{Status: out.GetStatus(), Code: out.Code, Detail: out.Detail, ProjectId: out.ProjectId, ProjectRoot: out.ProjectRoot}
	if out.ExpiresAtMillis != nil {
		expires := envelope.Decimal(uint64(out.GetExpiresAtMillis()))
		answer.ExpiresAtMillis = &expires
	}
	return answer, nil
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
