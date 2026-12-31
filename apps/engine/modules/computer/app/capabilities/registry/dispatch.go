package registry

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

const (
	// maximumBody bounds the body of a change or a command, as the engine does.
	maximumBody = 512 << 10
	// effectTime is the engine's own lease of a task request: it expires with it.
	effectTime = 15 * time.Second
	// codeDuplicate refuses a repeat of a request that is still under way.
	codeDuplicate = "duplicate_operation_id"
)

// ask sends what the tool stands for and gives the engine's answer, judged.
func (a *attempt) ask(ctx context.Context) *document.Object {
	switch a.tool.Family {
	case catalogue.Connection:
		return a.connection(ctx)
	case catalogue.Workspace:
		return a.files(ctx)
	case catalogue.Diagnostic:
		return a.diagnostic(ctx)
	case catalogue.Mutation:
		return a.mutation(ctx)
	case catalogue.Process:
		return a.process(ctx)
	case catalogue.Codex:
		return a.thread(ctx)
	case catalogue.Tasks:
		return a.task(ctx)
	}
	return a.failure("refused", "connector_method_unsupported")
}

// fault is a request that the engine gave no answer to.
type fault struct {
	status, code string
	// unsent is proven: the engine was never asked.
	unsent bool
}

// send asks the engine once.
func (a *attempt) send(ctx context.Context, method, operationID string, body *document.Object) (response.Reply, *fault) {
	answer, err := a.registry.session.Member.Call(ctx, client.MemberCall{
		Method: method, OperationID: operationID, Body: document.Compact(body),
	})
	if err != nil {
		out := &fault{status: "unknown", code: "computer_transport_failed"}
		if coded := (*failure.Error)(nil); errors.As(err, &coded) {
			out.code = coded.Code()
		}
		switch failure.Of(err) {
		case failure.Unavailable:
			out.status, out.unsent = "unavailable", true
		case failure.Refused:
			out.status = "refused"
			out.unsent = out.code == "invalid_request" || out.code == "connector_member_left" || out.code == "connector_call_cancelled"
		}
		return response.Reply{}, out
	}
	reply := response.Reply{Status: answer.Status, Code: answer.Code, RefusalReason: answer.RefusalReason,
		NativeRefusalReason: answer.NativeRefusalReason, Held: len(answer.Data) > 0}
	if reply.Held {
		// Data that is no JSON stays nil, which has no form of the wire.
		reply.Data, _ = document.Decode(answer.Data)
	}
	return reply, nil
}

func (a *attempt) call(id, operationID string, body *document.Object) response.Call {
	return response.Call{ID: id, OperationID: operationID, Body: body, Binding: a.registry.binding, Execution: a.registry.execution}
}

// joined is the members of several objects in order.
func joined(parts ...*document.Object) *document.Object {
	var pairs []document.Pair
	for _, part := range parts {
		for _, key := range part.Keys() {
			value, _ := part.Member(key)
			pairs = append(pairs, pair(key, value))
		}
	}
	return document.New(pairs...)
}

const (
	// How long a look into the log may be asked for, and how often.
	lookupTime  = 5 * time.Second
	lookupEvery = 25 * time.Millisecond
)

// owned is the body of a change or of a command: what was asked, and whose call
// it is.
func (a *attempt) owned(id string, input *document.Object) *document.Object {
	return joined(input, document.New(pair("execution", a.registry.execution), pair("callId", id)))
}

// sendable says that the engine can take a body.
func (a *attempt) sendable(body *document.Object) bool {
	return len(document.Compact(body)) <= maximumBody && a.registry.valid(a.tool.Asks, body)
}

func (a *attempt) mutation(ctx context.Context) *document.Object {
	input, operationID := a.input, ""
	if a.tool.Kind.Effect() {
		operationID = a.operationID
		input = input.Without("operationId").Without("expectedSha256")
		if held := a.input.Text("expectedSha256"); held != "" {
			input = input.With("expectedSHA256", held)
		}
	}
	body := a.owned(a.id, input)
	if !a.sendable(body) {
		return a.failure("refused", "invalid_connector_mutation_request")
	}
	reply, fault := a.send(ctx, a.tool.Method, operationID, body)
	verdict := response.Verdict{}
	switch {
	case fault == nil:
		verdict = response.Mutation(a.call(a.id, operationID, body), reply, a.registry.valid)
	case fault.code == codeDuplicate:
		// The first request may be running, so this is no refusal of the operation.
		verdict = response.Verdict{Status: "unknown", Code: response.MutationUnknown}
	default:
		verdict = a.unanswered(fault)
	}
	return a.answer(a.id, true, verdict)
}

// unanswered is a fault as the outcome of the call: what was never sent did
// nothing.
func (a *attempt) unanswered(fault *fault) response.Verdict {
	verdict := response.Verdict{Status: fault.status, Code: fault.code}
	if fault.unsent {
		if verdict.Status = "unavailable"; a.tool.Kind.Effect() {
			verdict.Status = "refused"
		}
	}
	return verdict
}

func (a *attempt) task(ctx context.Context) *document.Object {
	switch a.tool.Name {
	case "coding_task_status":
		input := document.New(pair("taskId", a.input.Text("taskId")))
		if a.input.Flag("includeEvidence") {
			input = input.With("includeEvidence", true)
		}
		verdict := a.tasked(ctx, a.tool, a.id, input)
		if a.input.Flag("includeResult") && verdict.Status == "ok" {
			verdict = a.withResult(ctx, verdict)
		}
		return a.answer(a.id, true, verdict)
	default:
		return a.answer(a.id, true, a.tasked(ctx, a.tool, a.id, a.input))
	}
}

// A missing text leaves the status intact. Losing access to the task
// withholds the entire answer, including the earlier row.
func (a *attempt) withResult(ctx context.Context, status response.Verdict) response.Verdict {
	missing := func(state, code string) response.Verdict {
		status.Data = status.Data.With("resultUnavailable", document.New(pair("status", state), pair("code", code)))
		return status
	}
	turn := status.Data.Text("row.dispatchId")
	if turn == "" {
		return missing("refused", "TASK_STATE_REFUSED")
	}
	id, err := a.registry.deps.IDs.NewID()
	if err != nil {
		return missing("unavailable", response.TaskUnread)
	}
	tool := catalogue.Tool{Method: catalogue.TaskResult, Asks: catalogue.TaskResultAsk, Answers: catalogue.TaskResultAnswer, Kind: catalogue.Read}
	result := a.tasked(ctx, tool, id, document.New(pair("taskId", a.input.Text("taskId")), pair("dispatchId", turn)))
	switch result.Code {
	case "TASK_UNAVAILABLE", "TASK_IDENTITY_MISMATCH", "TASK_NOT_FOUND", "TASK_CAPABILITY_UNAVAILABLE", "connector_member_left":
		return response.Verdict{Status: result.Status, Code: result.Code}
	}
	if result.Status != "ok" {
		return missing(result.Status, result.Code)
	}
	status.Data = status.Data.With("result", result.Data)
	return status
}

func (a *attempt) tasked(ctx context.Context, tool catalogue.Tool, id string, input *document.Object) response.Verdict {
	body, operationID, unproven := input, "", response.TaskUnread
	effect := tool.Kind.Effect()
	if effect {
		operationID, unproven = a.operationID, response.TaskUnknown
		body = body.Without("operationId").With("deadlineMillis", strconv.FormatInt(a.registry.deps.Clock.Now().Add(effectTime).UnixMilli(), 10))
	}
	if !a.registry.valid(tool.Asks, body) {
		return response.Verdict{Status: "refused", Code: "TASK_INPUT_INVALID"}
	}
	reply, fault := a.send(ctx, tool.Method, operationID, body)
	switch {
	case fault == nil:
		return response.Task(tool.Method, a.call(id, operationID, body), reply, tool.Answers, a.registry.valid)
	case effect && fault.code == codeDuplicate:
		return response.Verdict{Status: "unknown", Code: unproven}
	}
	return a.unanswered(fault)
}

func (a *attempt) thread(ctx context.Context) *document.Object {
	reply, fault := a.send(ctx, a.tool.Method, "", a.input)
	if fault != nil {
		return a.failure(fault.status, fault.code)
	}
	verdict := response.Thread(a.call(a.id, "", a.input), reply, a.registry.selection, a.tool.Answers, a.registry.valid)
	if verdict.Status != "ok" {
		return a.failure(verdict.Status, verdict.Code)
	}
	return document.New(pair("status", "ok"), pair("data", verdict.Data))
}

const (
	// How long one look at a running command waits, how often it looks, how long
	// output has to be quiet before it is worth answering, and the engine's page.
	lookTime  = 8 * time.Second
	lookEvery = 250 * time.Millisecond
	lookQuiet = time.Second
	lookPage  = 65536
)

const repeated = "This operationId already started this command: do not start it again. Read it with computer_shell_read by this operationId and the handle here."
