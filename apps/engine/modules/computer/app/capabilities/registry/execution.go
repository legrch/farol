package registry

import (
	"context"
	"regexp"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

// attempt is one call of one tool whose arguments passed their check.
type attempt struct {
	registry    *connection
	tool        catalogue.Tool
	input       *document.Object
	id          string
	operationID string
	// end records the end of the call.
	end func(*document.Object)
	// resent says that this connection sent the operation ID before and that
	// call may have had its effect. over is closed when nobody waits any more.
	resent bool
	over   <-chan struct{}
}

// changes says that the call may record something, so that one which was cut has
// no known outcome.
func (a *attempt) changes() bool {
	_, acknowledges := a.input.Member("checkId")
	return a.tool.Kind != catalogue.Read || acknowledges
}

// Effect names what the call may leave behind.
func (a *attempt) Effect() capabilityport.ToolEffect {
	id := a.operationID
	if a.tool.Kind == catalogue.Input {
		id = a.input.Text("inputOperationId")
	}
	return capabilityport.ToolEffect{
		Effect:      a.tool.Kind.Effect(),
		Changes:     a.changes(),
		Family:      string(a.tool.Kind),
		OperationID: id,
	}
}

// tried is the call in one attempt. Work that nobody waits for any more keeps an
// attempt of its own.
func (a *attempt) tried(attempt capabilityport.ToolAttempt) *attempt {
	one := *a
	one.resent, one.over = attempt.Resent, attempt.Over
	return &one
}

// Run asks the engine and says what came of it.
func (a *attempt) Run(ctx context.Context, attempt capabilityport.ToolAttempt) *document.Object {
	answer := outcome.Explain(a.tool.Name, a.tool.Kind, a.tried(attempt).ask(ctx), a.input.Flag("write"), attempt.Resent)
	if reason := a.registry.offer.ShellRefusal; reason != "" && answer.Text("status") == "ok" && (a.tool.Name == "computer_connection_status" || a.tool.Name == "computer_workspace_catalogue") {
		return answer.With("message", outcome.CommandsUnavailable(reason))
	}
	return answer
}

// Fail is an answer that no engine gave.
func (a *attempt) Fail(params capabilityport.FailParams) *document.Object {
	return a.tried(params.Attempt).failure(params.Status, params.Code)
}

// Finish names the workspace of a Read only refusal, records the end of the call
// and takes out what the caller sent itself.
func (a *attempt) Finish(ctx context.Context, params capabilityport.ToolFinishParams) *document.Object {
	answer := params.Answer

	if a.tool.Kind.Effect() && answer.Text("status") == "refused" && answer.Text("refusalReason") == "workspace_read_only" {
		answer = answer.With("message", outcome.ReadOnly(a.workspace(ctx), a.tool.Name == "computer_workspace_remove", params.Attempt.Resent))
	}
	a.end(answer)
	switch a.tool.Family {
	case catalogue.Workspace, catalogue.Diagnostic, catalogue.Mutation, catalogue.Process:
		answer = outcome.WithoutEcho(answer)
	}
	return answer
}

// recorded is what the log is told of a call that begins.
func (a *attempt) recorded() clientport.LogCall {
	call := clientport.LogCall{
		Source: string(a.registry.source),
		Kind:   a.tool.Name,
		Target: a.target(),
	}
	switch a.tool.Family {
	case catalogue.Tasks:
		call.RequestID = a.id
	case catalogue.Workspace:
		if a.tool.Name == "computer_workspace_read" {
			call.RequestID = a.id
		}
	case catalogue.Process:
		if a.tool.Kind == catalogue.Start {
			call.OperationID = a.operationID
			break
		}
		call.OperationID, call.SubjectID = a.input.Text("cancelOperationId"), a.operationID
		if a.tool.Kind == catalogue.Input {
			call.OperationID = a.input.Text("inputOperationId")
		}
		if a.operationID != "" {
			call.Target = a.started()
		}
	}
	return call
}

// target is what the call names itself.
func (a *attempt) target() clientport.JournalTarget {
	target := clientport.JournalTarget{WorkspaceID: a.input.Text("workspaceId"),
		RelativePath: a.input.Text("relativePath") + a.input.Text("relativeDirectory") + a.input.Text("relativeCwd")}
	if words := strings.FieldsFunc(a.input.Text("command"), codec.Blank); len(words) > 0 && word.MatchString(words[0]) {
		target.Command = words[0]
	}
	return target
}

// started is the target of the command that the call names, where this
// connection started it.
func (a *attempt) started() clientport.JournalTarget {
	target := clientport.JournalTarget{Unstarted: true}
	a.registry.locked(func(starts *ledger[start]) {
		if known := starts.get(a.operationID); known != nil && (known.handle == "" || known.handle == a.input.Text("handle")) {
			target = known.target
		}
	})
	return target
}

var word = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

var label = regexp.MustCompile(`^\P{Cc}{1,120}$`)

// workspace names the workspace as its owner does now, or else by its ID.
func (a *attempt) workspace(ctx context.Context) string {
	id := a.input.Text("workspaceId")
	if name := a.registry.log.Label(ctx, id); label.MatchString(name) {
		return name
	}
	return id
}

// failure is an answer that no engine gave, with its words.
func (a *attempt) failure(status, code string) *document.Object {
	answer := a.answer(a.id, false, response.Verdict{
		Status: status,
		Code:   code,
	})
	return outcome.Explain(a.tool.Name, a.tool.Kind, answer, false, a.resent)
}

// answer is a verdict as the caller gets it. The families give its status in one
// of two places.
func (a *attempt) answer(id string, first bool, verdict response.Verdict) *document.Object {
	var pairs []document.Pair
	add := func(when bool, key string, value any) {
		if when {
			pairs = append(pairs, pair(key, value))
		}
	}
	add(first, "status", verdict.Status)
	add(true, "requestId", id)
	add(true, "context", a.registry.context)
	// The tasks' own answer to a look names the operation in its data only.
	look := first && a.tool.Family == catalogue.Tasks && a.tool.Kind == catalogue.Read
	add(a.operationID != "" && !look, "operationId", a.operationID)
	if a.tool.Kind == catalogue.Input {
		add(true, "inputOperationId", a.input.Text("inputOperationId"))
	}
	cancel := a.input.Text("cancelOperationId")
	add(cancel != "", "cancelOperationId", cancel)
	add(!first, "status", verdict.Status)
	add(verdict.Data != nil, "data", verdict.Data)
	add(verdict.Status != "ok", "code", verdict.Code)
	add(verdict.Status != "ok", "retry", "never")
	add(verdict.RefusalReason != "", "refusalReason", verdict.RefusalReason)
	add(verdict.NativeRefusalReason != "", "nativeRefusalReason", verdict.NativeRefusalReason)
	add(verdict.Refusal != nil, "refusal", verdict.Refusal)
	return document.New(pairs...)
}
