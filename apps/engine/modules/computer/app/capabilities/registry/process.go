package registry

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

func (a *attempt) process(ctx context.Context) *document.Object {
	if a.resent && a.registry.offer.Commands == authority.FullCommands && (a.tool.Kind == catalogue.Start || a.tool.Kind == catalogue.Input || a.tool.Kind == catalogue.Cancel) {
		return a.failure("unknown", "PROCESS_OUTCOME_UNKNOWN")
	}
	if a.tool.Name == "computer_shell_list" {
		return a.processed(ctx, a.id, "", a.input)
	}
	switch a.tool.Kind {
	case catalogue.Input:
		return a.processed(ctx, a.id, a.input.Text("inputOperationId"), a.input.Without("inputOperationId"))
	case catalogue.Start:
		return a.start(ctx)
	case catalogue.Cancel:
		id := a.input.Text("cancelOperationId")
		return a.processed(ctx, a.id, id, a.input.Without("cancelOperationId"))
	}
	input := a.input
	for _, name := range []string{"stdoutOffset", "stderrOffset"} {
		input = input.Without(name).With(name, strconv.FormatUint(a.input.Count(name), 10))
	}
	if input.Flag("tail") {
		return a.processed(ctx, a.id, "", input)
	}
	return a.watched(ctx, input)
}

// moded holds a command call to the mode in force, which one published form
// cannot say. It gives the call as the engine takes it, or what to tell a
// caller whose call is in the other mode's form. A call that is not taken keeps
// its own input.
func (r *connection) moded(tool catalogue.Tool, input *document.Object) (*document.Object, string) {
	full := r.offer.Commands == authority.FullCommands
	switch tool.Name {
	case "computer_shell_start":
		switch {
		case full && !catalogue.FullForm(input):
			return input, outcome.StartsFull
		case full:
			return input, ""
		case !catalogue.WorkspaceForm(input):
			return input, outcome.StartsWorkspace
		}
		// The engine takes no access for Workspace only.
		return input.Without("access"), ""
	case "computer_shell_read":
		switch {
		case full:
		case catalogue.WorkspaceWindow(input):
			return input.Without("tail"), ""
		case r.offer.Commands == authority.WorkspaceCommands:
			return input, outcome.ReadsWorkspace
		}
	}
	return input, ""
}

// sent says that this connection sent a start under the ID and holds that it
// ran or may have.
func (r *connection) sent(operationID string) (found bool) {
	r.locked(func(starts *ledger[start]) { found = starts.get(operationID) != nil })
	return found
}

// processed asks one method of a command and gives its answer.
func (a *attempt) processed(ctx context.Context, id, operationID string, input *document.Object) *document.Object {
	body := a.owned(id, input)
	if !a.sendable(body) {
		return a.failure("refused", "invalid_connector_process_request")
	}
	reply, fault := a.send(ctx, a.tool.Method, operationID, body)
	verdict := response.Verdict{}
	switch {
	case fault == nil:
		verdict = response.Process(a.call(id, operationID, body), reply, a.tool.Answers, a.registry.valid)
	case fault.unsent:
		verdict = a.unanswered(fault)
	default:
		verdict = response.Verdict{
			Status: "unknown",
			Code:   fault.code,
		}
	}
	return a.answer(id, true, verdict)
}

// watched looks at a command that still runs again here, so that the caller asks
// once for what a command writes over several seconds. Each look is a read of its
// own, and reads change nothing.
func (a *attempt) watched(ctx context.Context, input *document.Object) *document.Object {
	deps := a.registry.deps
	began := deps.Clock.Now()
	answer := a.processed(ctx, a.id, "", input)
	written, since := uint64(0), began
	for {
		data := answer.At("data")
		if answer.Text("status") != "ok" || data.Text("state") != "running" {
			return answer
		}
		now, total, most := deps.Clock.Now(), uint64(0), uint64(0)
		for _, stream := range []string{"stdout", "stderr"} {
			bytes := outcome.Decimal(data.Text(stream + "Bytes"))
			total += bytes
			most = max(most, bytes-outcome.Decimal(data.Text(stream+"Offset")))
		}
		if total != written {
			written, since = total, now
		}
		if now.Sub(began) >= lookTime || most >= lookPage || most > 0 && now.Sub(since) >= lookQuiet {
			return answer
		}
		tick, stop := deps.Timers.Timer(lookEvery)
		select {
		case <-tick:
		case <-a.over:
		}
		stop()
		select {
		case <-a.over:
			return answer
		default:
		}
		id, err := deps.IDs.NewID()
		if err != nil {
			return answer
		}
		later := a.processed(ctx, id, "", input)
		// A look that was never served takes nothing from the one already held.
		if later.Text("status") == "unavailable" {
			return answer
		}
		answer = later
	}
}

// start sends one command once. Where the same request comes again and its first
// answer did not arrive, the handle of the command it started is this
// connection's to give.
func (a *attempt) start(ctx context.Context) *document.Object {
	input := a.input.Without("operationId").Without("stdin")
	stdin, piped := a.input.Member("stdin")
	// Which request this is, without keeping the command or its input.
	asked := digest.Of(document.Compact([]any{input, stdin}))
	var known *start
	first := false
	a.registry.locked(func(starts *ledger[start]) {
		if known = starts.get(a.operationID); known == nil {
			known, first = starts.add(a.operationID, &start{
				asked:  asked,
				target: a.target(),
			}), true
		}
	})
	if !first && a.registry.offer.Commands == authority.FullCommands {
		return a.failure("unknown", "PROCESS_OUTCOME_UNKNOWN")
	}
	if piped {
		input = input.With("stdin", stdin)
	}
	answer := a.processed(ctx, a.id, a.operationID, input)
	status, data := answer.Text("status"), answer.At("data")
	a.registry.locked(func(starts *ledger[start]) {
		switch {
		case status == "refused":
			if first {
				starts.drop(a.operationID, known)
			}
		case first && data != nil:
			known.handle = data.Text("handle")
		case status != "ok" && known.asked == asked && known.handle != "":
			answer = answer.With("data", document.New(pair("handle", known.handle))).With("message", repeated)
		}
	})
	return answer
}
