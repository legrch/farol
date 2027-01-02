package registry

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

func (a *attempt) connection(ctx context.Context) *document.Object {
	r := a.registry
	if r.source == audit.Claude {
		return a.answer(a.id, true, response.Verdict{
			Status: "ok",
			Data: document.New(
				pair("connection", "responding"),
				pair("client", "claude"),
				pair("commands", string(r.offer.Commands)),
				pair("fileReads", r.offer.Serves("computer.workspace.read")),
				pair("fileMutations", r.offer.Serves("computer.workspace.write")),
				pair("newFileOrCommandTests", false),
			),
		})
	}
	verdict := a.verified(ctx, joined(document.New(pair("binding", r.binding)), a.input))
	if verdict.Status != "ok" {
		return a.failure(verdict.Status, verdict.Code)
	}
	// Registration is no proof that a tool may be used now, or was.
	registered := func(method string) string {
		if r.offer.Serves(method) {
			return "registered_not_tested"
		}
		return "not_registered"
	}
	// A method of a command job is no proof that its tool is offered.
	offered := func(name string) string {
		if r.offer.Offers(r.tools[name]) {
			return "registered_not_tested"
		}
		return "not_registered"
	}
	commands := "off"
	switch {
	case r.offer.Commands == authority.WorkspaceCommands || r.offer.Commands == authority.FullCommands:
		commands = string(r.offer.Commands)
	case r.offer.ShellRefusal != "":
		// The owner has them on, and the engine withholds them.
		commands = "unavailable"
	}
	verdict.Data = document.New(
		pair("connection", "responding"),
		pair("verification", verdict.Data),
		pair("capabilities", document.New(
			pair("fileReads", "registered_not_tested"),
			pair("fileMutations", registered("computer.workspace.write")),
			pair("shell", registered("computer.process.start")),
			pair("commands", commands),
			pair("shellList", offered("computer_shell_list")),
			pair("shellInput", offered("computer_shell_input")),
			pair("taskReads", registered("task.handoff.list")),
			pair("taskCreate", registered("task.handoff.create")),
			pair("taskControl", registered("task.handoff.message")),
		)),
		pair("newFileOrCommandTests", false),
	)
	return a.answer(a.id, true, verdict)
}

func (a *attempt) verified(ctx context.Context, body *document.Object) response.Verdict {
	reply, fault := a.send(ctx, a.tool.Method, "", body)
	if fault != nil {
		return response.Verdict{
			Status: fault.status,
			Code:   fault.code,
		}
	}
	return response.Connection(a.call(a.id, "", body), reply, a.tool.Answers, a.registry.valid)
}

func (a *attempt) files(ctx context.Context) *document.Object {
	input := a.input
	_, from := input.Member("offset")
	_, size := input.Member("length")
	if from || size {
		length := input.Count("length")
		if !size {
			length = 65536
		}
		input = input.Without("offset").Without("length").With("range", document.New(
			pair("offset", strconv.FormatUint(input.Count("offset"), 10)), pair("length", float64(length))))
	}
	body := joined(a.registry.execution.With("callId", a.id), input)
	if !a.registry.valid(a.tool.Asks, body) {
		return a.failure("refused", "invalid_computer_request")
	}
	reply, fault := a.send(ctx, a.tool.Method, "", body)
	if fault != nil {
		return a.failure(fault.status, fault.code)
	}
	return a.answer(a.id, false, response.Workspace(a.call(a.id, "", body), reply, a.tool.Answers, a.tool.Refusal, a.registry.valid))
}

// untaken says that no handler ran: the request was never sent, or the engine
// had no room for it.
func untaken(reply response.Reply, fault *fault) bool {
	if fault != nil {
		return fault.unsent && fault.status == "unavailable"
	}
	return reply.Status == "unavailable" && (reply.Code == "handler_backpressure" || reply.Code == "capability_unavailable")
}
