package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

func (a *attempt) diagnostic(ctx context.Context) *document.Object {
	found := func(pairs ...document.Pair) *document.Object {
		return a.answer(a.id, false, response.Verdict{
			Status: "ok",
			Data:   document.New(pairs...),
		})
	}
	unavailable := found(pair("lookup", "unavailable"))
	deps := a.registry.deps
	until := deps.Clock.Now().Add(lookupTime)
	flushed := a.registry.log.Flush(ctx, lookupTime)
	if !flushed.OK {
		return found(pair("lookup", "incomplete"))
	}
	diagnostics, err := document.Decode(flushed.Diagnostics)
	id, unnamed := deps.IDs.NewID()
	if err != nil || unnamed != nil {
		return unavailable
	}
	subject := a.input.Text("requestId")
	body := document.New(
		pair("writer", flushed.Writer), pair("diagnostics", diagnostics), pair("requestId", subject),
		pair("read", joined(a.registry.execution.With("callId", id), a.input.Without("requestId"))),
	)
	reply, fault := a.send(ctx, a.tool.Method, "", body)
	// A look that nobody took is asked again: it changes nothing.
	for untaken(reply, fault) && deps.Clock.Now().Add(lookupEvery).Before(until) {
		tick, stop := deps.Timers.Timer(lookupEvery)
		<-tick
		stop()
		reply, fault = a.send(ctx, a.tool.Method, "", body)
	}
	if fault != nil {
		return unavailable
	}
	// A look the engine would not serve is not a log without an answer: it keeps
	// its class and its code.
	if (reply.Status == "refused" || reply.Status == "unknown") && reply.Code != "" {
		return a.failure(reply.Status, reply.Code)
	}
	data, _ := reply.Data.(*document.Object)
	if reply.Status != "ok" || data == nil || !a.registry.valid(a.tool.Answers, data) {
		return unavailable
	}
	if data.Text("status") != "found" {
		return found(pair("lookup", data.Text("status")))
	}
	stage, reason := data.Text("stage"), data.Text("reason")
	if !authority.SafeWorkspaceReadDiagnostic(stage, reason) {
		return unavailable
	}
	return found(pair("lookup", "found"), pair("subjectRequestId", subject),
		pair("diagnostic", document.New(pair("stage", stage), pair("reason", reason))))
}
