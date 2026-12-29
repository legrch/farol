package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/response"
)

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

// untaken says that no handler ran: the request was never sent, or the engine
// had no room for it.
func untaken(reply response.Reply, fault *fault) bool {
	if fault != nil {
		return fault.unsent && fault.status == "unavailable"
	}
	return reply.Status == "unavailable" && (reply.Code == "handler_backpressure" || reply.Code == "capability_unavailable")
}
