package registry

import (
	"context"
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

const (
	codeStopping      = "COMPUTER_MCP_STOPPING"
	codeAbortedBefore = "computer_mcp_aborted_before_dispatch"
	codeAbortedAfter  = "computer_mcp_aborted_after_dispatch"
)

// attempt is one call of one tool whose arguments passed their check.
type attempt struct {
	registry    *Registry
	tool        catalogue.Tool
	input       *document.Object
	id          string
	operationID string
	// resent says that this connection sent the operation ID before and that
	// call may have had its effect.
	resent bool
	// lost says that the connection ended under a request.
	lost bool
}

// changes says that the call may record something, so that one which was cut has
// no known outcome.
func (a *attempt) changes() bool {
	_, acknowledges := a.input.Member("checkId")
	return a.tool.Kind != catalogue.Read || acknowledges
}

func (a *attempt) stopping() bool {
	life := a.registry.deps.Lifecycle
	return life != nil && life.Stopping()
}

// run asks the engine and says what came of it.
func (a *attempt) run(ctx context.Context) *document.Object {
	if ctx.Err() != nil {
		return a.failure("refused", codeAbortedBefore)
	}
	life := a.registry.deps.Lifecycle
	release, overdue := func() {}, (<-chan struct{})(nil)
	if life != nil {
		if release = life.Enter(); release == nil {
			return a.failure("refused", codeStopping)
		}
		overdue = life.Overdue()
	}
	if a.stopping() {
		release()
		return a.failure("refused", codeStopping)
	}
	forget := a.mark()
	working := make(chan *document.Object, 1)
	go func() { working <- a.ask(ctx) }()
	var answer *document.Object
	select {
	case answer = <-working:
	case <-overdue:
		// An answer that is already here stands.
		select {
		case answer = <-working:
		default:
		}
	}
	if answer != nil {
		answer = a.settled(ctx, answer)
	} else {
		// Answered by a closing process while the engine still has the call, which
		// stays under way until it returns.
		finished := release
		release = func() {}
		go func() {
			<-working
			finished()
		}()
		status := "unavailable"
		if a.changes() {
			status = "unknown"
		}
		answer = a.failure(status, codeStopping)
	}
	effect := a.tool.Kind.Effect()
	if effect && life != nil && answer.Text("status") == "unknown" {
		life.EffectUnknown()
	}
	if effect && answer.Text("status") == "refused" && answer.Text("refusalReason") == "workspace_read_only" {
		answer = answer.With("message", outcome.ReadOnly(a.workspace(ctx), a.tool.Name == "computer_workspace_remove", a.resent))
	}
	release()
	switch answer.Text("status") {
	case "refused", "unavailable", "unsupported":
		forget()
	}
	switch a.tool.Family {
	case catalogue.Workspace, catalogue.Diagnostic, catalogue.Mutation, catalogue.Process:
		answer = outcome.WithoutEcho(answer)
	}
	return answer
}

// settled is what an answer counts for once it is here.
func (a *attempt) settled(ctx context.Context, answer *document.Object) *document.Object {
	answer = outcome.Explain(a.tool.Name, a.tool.Kind, answer, a.input.Flag("write"), a.resent)
	// The engine ends what a Stop overtakes and says so itself: that answer is
	// classified already and stays.
	ended := answer.Text("status") == "refused" && answer.Text("code") == codeStopping
	if ctx.Err() != nil {
		answer = a.failure("unknown", codeAbortedAfter)
	} else if a.stopping() && !ended {
		answer = a.failure("unknown", codeStopping)
	}
	// A closing process that got no outcome of a read has read nothing.
	life := a.registry.deps.Lifecycle
	_, held := answer.Member("data")
	if !a.changes() && !held && answer.Text("status") == "unknown" && (a.lost || life != nil && life.Closing()) {
		answer = a.failure("unavailable", answer.Text("code"))
	}
	return answer
}

// mark remembers that an effect is about to be sent. The returned func takes it
// back for a call that had none; another call with the same operation ID may
// have had one, and its mark stays.
func (a *attempt) mark() func() {
	if !a.tool.Kind.Effect() {
		return func() {}
	}
	id := string(a.tool.Kind) + " " + a.operationID
	var calls *int
	a.registry.locked(func(held *memory) {
		if calls = held.sent.get(id); calls == nil {
			calls = held.sent.add(id, new(int))
		} else {
			a.resent = true
		}
		*calls++
	})
	return func() {
		a.registry.locked(func(held *memory) {
			if *calls--; *calls == 0 {
				held.sent.drop(id, calls)
			}
		})
	}
}

var label = regexp.MustCompile(`^\P{Cc}{1,120}$`)

// workspace names the workspace as its owner does now, or else by its ID.
func (a *attempt) workspace(ctx context.Context) string {
	id := a.input.Text("workspaceId")
	if journal := a.registry.deps.Journal; journal != nil {
		if name := journal.Label(ctx, id); label.MatchString(name) {
			return name
		}
	}
	return id
}

// failure is an answer that no engine gave, with its words.
func (a *attempt) failure(status, code string) *document.Object {
	answer := a.answer(a.id, false, response.Verdict{Status: status, Code: code})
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
