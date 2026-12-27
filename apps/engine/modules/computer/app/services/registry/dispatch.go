package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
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
	case catalogue.Verification:
		return a.verification(ctx)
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

var check = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

func (a *attempt) connection(ctx context.Context) *document.Object {
	r := a.registry
	if _, asked := a.input.Member("checkId"); asked && !check.MatchString(a.input.Text("checkId")) {
		return a.failure("refused", "invalid_connector_status_check_id")
	}
	verdict := a.verified(ctx, joined(document.New(pair("binding", r.binding)), a.input))
	if verdict.Status != "ok" {
		return a.failure(verdict.Status, verdict.Code)
	}
	attachment := "not_checked"
	if verdict.Data.At("receipt") != nil || verdict.Data.At("catalogueReceipt") != nil {
		attachment = "verified"
	}
	// Registration is no proof that a tool may be used now, or was.
	registered := func(method string) string {
		if r.offer.Serves(method) {
			return "registered_not_tested"
		}
		return "not_registered"
	}
	verdict.Data = document.New(
		pair("connection", "responding"),
		pair("attachment", attachment),
		pair("verification", verdict.Data),
		pair("capabilities", document.New(
			pair("fileReads", "registered_not_tested"),
			pair("fileMutations", registered("computer.workspace.write")),
			pair("shell", registered("computer.process.start")),
			pair("tasks", "not_registered"),
		)),
		pair("newFileOrCommandTests", false),
	)
	return a.answer(a.id, true, verdict)
}

func (a *attempt) verification(ctx context.Context) *document.Object {
	body := a.input.With("callId", a.id)
	if !a.registry.valid(a.tool.Asks, body) {
		return a.failure("refused", "invalid_connector_verification")
	}
	// A stale or invented phrase is refused before anything is sent.
	sum := sha256.Sum256([]byte(a.input.Text("challenge")))
	if hex.EncodeToString(sum[:]) != a.registry.session.Launch.ChallengeSHA256 {
		return a.failure("refused", "CONNECTOR_VERIFICATION_CHALLENGE_MISMATCH")
	}
	verdict := a.verified(ctx, body)
	if verdict.Status != "ok" {
		return a.failure(verdict.Status, verdict.Code)
	}
	return a.answer(a.id, true, verdict)
}

func (a *attempt) verified(ctx context.Context, body *document.Object) response.Verdict {
	reply, fault := a.send(ctx, a.tool.Method, "", body)
	if fault != nil {
		return response.Verdict{Status: fault.status, Code: fault.code}
	}
	return response.Verification(a.call(a.id, "", body), reply, a.registry.session.Launch.ChallengeSHA256, a.tool.Answers, a.registry.valid)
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

const (
	// How long a look into the log may be asked for, and how often.
	lookupTime  = 5 * time.Second
	lookupEvery = 25 * time.Millisecond
)

// untaken says that no handler ran: the request was never sent, or the engine
// had no room for it.
func untaken(reply response.Reply, fault *fault) bool {
	if fault != nil {
		return fault.unsent && fault.status == "unavailable"
	}
	return reply.Status == "unavailable" && (reply.Code == "handler_backpressure" || reply.Code == "capability_unavailable")
}

func (a *attempt) diagnostic(ctx context.Context) *document.Object {
	found := func(pairs ...document.Pair) *document.Object {
		return a.answer(a.id, false, response.Verdict{Status: "ok", Data: document.New(pairs...)})
	}
	unavailable := found(pair("lookup", "unavailable"))
	deps := a.registry.deps
	until := deps.Clock.Now().Add(lookupTime)
	writer, counts, ok := a.registry.journal.Flush(ctx, lookupTime)
	if !ok {
		return found(pair("lookup", "incomplete"))
	}
	diagnostics, err := document.Decode(counts)
	id, unnamed := deps.IDs.NewID()
	if err != nil || unnamed != nil {
		return unavailable
	}
	subject := a.input.Text("requestId")
	body := document.New(
		pair("writer", writer), pair("diagnostics", diagnostics), pair("requestId", subject),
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
	if !response.Diagnostic(stage, reason) {
		return unavailable
	}
	return found(pair("lookup", "found"), pair("subjectRequestId", subject),
		pair("diagnostic", document.New(pair("stage", stage), pair("reason", reason))))
}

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
			verdict.Data = a.withResult(ctx, verdict.Data)
		}
		return a.answer(a.id, true, verdict)
	default:
		return a.answer(a.id, true, a.tasked(ctx, a.tool, a.id, a.input))
	}
}

// withResult is a status with the text of its current turn. A text that cannot
// be read is named beside the status, which still holds.
func (a *attempt) withResult(ctx context.Context, status *document.Object) *document.Object {
	missing := func(state, code string) *document.Object {
		return status.With("resultUnavailable", document.New(pair("status", state), pair("code", code)))
	}
	turn := status.Text("row.dispatchId")
	if turn == "" {
		return missing("refused", "TASK_STATE_REFUSED")
	}
	id, err := a.registry.deps.IDs.NewID()
	if err != nil {
		return missing("unavailable", response.TaskUnread)
	}
	tool := catalogue.Tool{Method: catalogue.TaskResult, Asks: catalogue.TaskResultAsk, Answers: catalogue.TaskResultAnswer, Kind: catalogue.Read}
	verdict := a.tasked(ctx, tool, id, document.New(pair("taskId", a.input.Text("taskId")), pair("dispatchId", turn)))
	if verdict.Status != "ok" {
		return missing(verdict.Status, verdict.Code)
	}
	return status.With("result", verdict.Data)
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

func (a *attempt) process(ctx context.Context) *document.Object {
	switch a.tool.Kind {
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
	return a.watched(ctx, input)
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
		verdict = response.Verdict{Status: "unknown", Code: fault.code}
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

const repeated = "This operationId already started this command: do not start it again. Read it with computer_shell_read by this operationId and the handle here."

// start sends one command once. Where the same request comes again and its first
// answer did not arrive, the handle of the command it started is this
// connection's to give.
func (a *attempt) start(ctx context.Context) *document.Object {
	input := a.input.Without("operationId").Without("stdin")
	stdin, piped := a.input.Member("stdin")
	// Which request this is, without keeping the command or its input.
	sum := sha256.Sum256(document.Compact([]any{input, stdin}))
	asked := hex.EncodeToString(sum[:])
	var known *start
	first := false
	a.registry.locked(func(starts *ledger[start]) {
		if known = starts.get(a.operationID); known == nil {
			known, first = starts.add(a.operationID, &start{asked: asked, target: a.target()}), true
		}
	})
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
