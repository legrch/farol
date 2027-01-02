// Package verdict owns how an operation ended and the code that says so: the
// closed vocabulary and the rules that read an answer into it.
package verdict

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

// How an operation ended.
const (
	Done    = "done"
	Refused = "refused"
	Failed  = "failed"
	Unknown = "unknown"
	Pending = "pending"
)

// Codes the rules give where an answer holds none that says enough.
const (
	Unmapped          = "OPERATION_CODE_UNMAPPED"
	providerError     = "provider_error"
	outcomeUnknown    = "OPERATION_OUTCOME_UNKNOWN"
	resultUnconfirmed = "OPERATION_RESULT_UNCONFIRMED"
)

// outcomes is the closed vocabulary: every code and outcome kind that may be
// recorded or classified, and what each says on its own. An unlisted value is
// unknown; no suffix or substring is ever read.
var outcomes = func() map[string]string {
	all := map[string]string{}
	for outcome, list := range map[string]string{
		Done:    doneList,
		Refused: refusedList,
		Failed:  failedList,
		Unknown: unknownList,
		Pending: pendingList,
	} {
		for _, code := range strings.Fields(list) {
			all[code] = outcome
		}
	}
	return all
}()

var kinds = fields.Set(kindList)

// Listed says that a kind is one of the closed vocabulary.
func Listed(kind string) bool {
	return kinds[kind]
}

// Known says that a word is one of the closed vocabulary.
func Known(word string) bool {
	return outcomes[word] != ""
}

// Verdict is how one operation ended and the code that says so, "" for none.
type Verdict struct {
	Outcome string
	Code    string
}

// systemCodes are the errno codes and the abort name of the desktop, as codes of
// the vocabulary. Only a local file error is a definite failure: every
// transport, timing or abort error can follow a delivered request.
var systemCodes = map[string]string{
	"ENOENT":       "OPERATION_IO_FAILED",
	"EACCES":       "OPERATION_IO_FAILED",
	"EPERM":        "OPERATION_IO_FAILED",
	"ECONNREFUSED": "unreachable",
	"ECONNRESET":   "transport_closed",
	"EPIPE":        "transport_closed",
	"ETIMEDOUT":    "timeout",
	"AbortError":   "unconfirmed",
	"ABORT_ERR":    "unconfirmed",
}

// said is the code or state a member holds: its string, or for a number the
// number as written, which no code is.
func said(raw json.RawMessage) string {
	if value, ok := fields.Text(raw); ok {
		return value
	}
	return "\x00" + string(raw)
}

// httpStatus is a member that is an HTTP status number.
func httpStatus(raw json.RawMessage) (float64, bool) {
	value, err := strconv.ParseFloat(string(raw), 64)
	return value, err == nil && value == float64(int64(value)) && value >= 100 && value <= 599
}

// confirmedRead reports an exited read of a process that confirms an
// observation, even for a failed exit: it establishes neither the success of the
// command nor durable retention.
func confirmedRead(data fields.Object) bool {
	is := func(key string, values ...string) bool {
		value, ok := fields.Text(data[key])
		return ok && slices.Contains(values, value)
	}
	cleanup := false
	if is("state", "terminal") {
		cleanup = is("groupCleanup", "confirmed") && is("descendantCleanup", "confirmed")
	} else {
		cleanup = is("state", "exited") && is("supervisorState", "exited") &&
			is("groupCleanup", "confirmed", "unverified") && is("descendantCleanup", "confirmed", "unverified") &&
			(is("groupCleanup", "unverified") || is("descendantCleanup", "unverified"))
	}
	if _, supervised := data["supervisorState"]; supervised && !is("supervisorState", "exited") {
		return false
	}
	if !cleanup || !is("rootState", "exited") || string(data["rootWaited"]) != "true" || string(data["outputDrained"]) != "true" {
		return false
	}
	signal, signalled := fields.Integer(data["exitSignal"], 0, 128)
	if code, exited := data["exitCode"]; exited {
		_, ok := fields.Integer(code, 0, 255)
		return ok && signalled && signal == 0
	}
	return signalled && signal >= 1
}

// result reads only closed code and state members of one answer. Unknown
// evidence dominates every terminal assertion, "ok" included, and pending
// evidence dominates them until settlement is confirmed.
func result(v fields.Object) Verdict {
	failure, evidence, data := fields.Child(v, "error"), fields.Child(v, "evidence"), fields.Child(v, "data")
	attempt, setup := fields.Child(v, "connectorAttempt"), fields.Child(v, "connectorSetup")
	// The client's polling state says how its polls go, nothing of the action.
	if fields.TextIs(evidence["kind"], "connector.polling") {
		evidence = fields.Object{"code": evidence["code"]}
	}
	var errorText json.RawMessage
	if _, ok := fields.Text(v["error"]); ok {
		errorText = v["error"]
	}
	var abort json.RawMessage
	if fields.TextIs(failure["name"], "AbortError") || fields.TextIs(v["name"], "AbortError") {
		abort = []byte(`"AbortError"`)
	}
	var codes []string
	for _, raw := range []json.RawMessage{v["reason"], failure["code"], v["code"], errorText, evidence["code"], data["code"],
		fields.Child(data, "error")["code"], fields.Child(data, "failure")["code"], fields.Child(v, "failure")["code"], setup["code"], abort} {
		if !fields.Present(raw) || fields.TextIs(raw, "") {
			continue
		}
		code := said(raw)
		if mapped, ok := systemCodes[code]; ok {
			code = mapped
		}
		codes = append(codes, code)
	}
	dataState := data["state"]
	if confirmedRead(data) {
		dataState = []byte(`"completed"`)
	}
	status, hasStatus := httpStatus(v["status"])
	var states []string
	for _, raw := range []json.RawMessage{v["status"], v["state"], v["phase"], v["outcome"], v["kind"],
		failure["kind"], failure["state"], failure["outcome"], evidence["state"], evidence["outcome"], evidence["phase"],
		data["status"], dataState, data["phase"], data["outcome"], attempt["outcome"], setup["state"]} {
		if !fields.Present(raw) || raw[0] == '{' || raw[0] == '[' {
			continue
		}
		// HTTP is a transport assertion, not a state.
		if number, ok := httpStatus(raw); ok && hasStatus && number == status {
			continue
		}
		states = append(states, said(raw))
	}
	known := func(value string) bool { return outcomes[value] != "" }
	unlisted := func(value string) bool { return !known(value) }
	if slices.ContainsFunc(codes, unlisted) || slices.ContainsFunc(states, unlisted) {
		return Verdict{Unknown, Unmapped}
	}
	first := ""
	if len(codes) > 0 {
		first = codes[0]
	}
	coded := func(outcome string) (string, bool) {
		n := slices.IndexFunc(codes, func(code string) bool { return outcomes[code] == outcome })
		if n < 0 {
			return "", false
		}
		return codes[n], true
	}
	stated := func(outcome string) bool {
		return slices.ContainsFunc(states, func(state string) bool { return outcomes[state] == outcome })
	}
	for _, uncertain := range []string{Unknown, Pending} {
		if code, ok := coded(uncertain); ok {
			return Verdict{uncertain, code}
		} else if stated(uncertain) {
			return Verdict{uncertain, first}
		}
	}
	// An explicit refusal or failure is kept rather than guessed from "ok".
	for _, state := range states {
		if outcome := outcomes[state]; outcome == Refused || outcome == Failed {
			return Verdict{outcome, first}
		}
	}
	or := func(code string) string {
		if first != "" {
			return first
		}
		return code
	}
	if hasStatus && status >= 500 {
		return Verdict{Failed, or("HTTP_OPERATION_FAILED")}
	}
	if hasStatus && status >= 400 {
		return Verdict{Refused, or("HTTP_OPERATION_REJECTED")}
	}
	for _, code := range codes {
		if outcomes[code] != Done {
			return Verdict{outcomes[code], first}
		}
	}
	if string(v["ok"]) == "false" || fields.Present(v["error"]) {
		return Verdict{Unknown, or(resultUnconfirmed)}
	}
	return Verdict{Done, first}
}

// coded is the verdict of an answer that holds a code alone.
func coded(code string) Verdict {
	return result(fields.Object{"code": fields.Marshal(code)})
}

// observed classifies a completed tool request without promoting the process it
// observes.
func observed(kind string, v fields.Object) Verdict {
	data, evidence := fields.Child(v, "data"), fields.Child(v, "evidence")
	operation, named := fields.Text(evidence["operationId"])
	if (kind == "chatgpt.run-deep-test" || kind == "chatgpt.run-connection-test") && string(v["ok"]) == "true" &&
		fields.TextIs(evidence["kind"], "chatgpt.deep-test-result") && named && uuid.V4(operation) {
		return deepTest(evidence)
	}
	if fields.TextIs(v["status"], "ok") && kind == "computer_shell_read" && fields.TextIs(data["state"], "running") {
		return result(fields.With(v, "data", string(fields.Encoded(fields.With(data, "state", `"completed"`)))))
	}
	if fields.TextIs(v["status"], "ok") && kind == "computer_shell_cancel" && fields.TextIs(data["status"], "requested") {
		return result(fields.With(v, "data", string(fields.Encoded(fields.With(data, "status", `"completed"`)))))
	}
	return result(v)
}

// deepTest is what the evidence of a finished deep test says of it.
func deepTest(evidence fields.Object) Verdict {
	raw, code := evidence["code"], ""
	if fields.Present(raw) {
		if code = said(raw); outcomes[code] == "" {
			return Verdict{Unknown, Unmapped}
		}
	}
	state, _ := fields.Text(evidence["state"])
	switch {
	case state == "failed_before_submit" || state == "not_authenticated":
		return Verdict{Refused, code}
	case state == "outcome_unknown":
		return Verdict{Unknown, code}
	case state == "send_requested" && fields.Null(raw):
		return Verdict{Done, "CHATGPT_SEND_REQUESTED"}
	case state == "completed" && fields.Null(raw):
		return Verdict{Done, ""}
	}
	return Verdict{Unknown, resultUnconfirmed}
}

// classifying are the members by which a rejection says how it ended.
var classifying = []string{"state", "status", "outcome", "kind", "code", "error", "reason"}

// answered is how an action of kind ended by what it answered, value being the
// closed view of its result or, where rejected, of what it threw.
func answered(kind string, value json.RawMessage, rejected bool) Verdict {
	v, _ := fields.Members(value)
	if rejected {
		if !slices.ContainsFunc(classifying, func(key string) bool { _, ok := v[key]; return ok }) {
			return coded(outcomeUnknown)
		}
		return result(fields.With(v, "ok", "false"))
	}
	switch {
	case kind == "connection.health" && fields.Null(value):
		return coded(outcomeUnknown)
	case kind == "connection.health" && string(value) == "false":
		return coded("CONNECTION_HEALTH_FAILED")
	case kind == "chatgpt.consult.send" && fields.TextIs(v["status"], "submitted"):
		return result(fields.With(v, "status", `"completed"`))
	}
	return observed(kind, v)
}

// Recordable is v as a row holds it: an unlisted code is a provider's error, and
// a code that says unknown or pending overrides what was stated beside it. It
// reports a code that had no place in the vocabulary.
func Recordable(v Verdict, coded bool) (Verdict, bool) {
	if !coded {
		return v, false
	}
	if outcomes[v.Code] == "" {
		v.Code = providerError
	}
	if mapped := outcomes[v.Code]; mapped == Unknown || mapped == Pending {
		v.Outcome = mapped
	}
	return v, v.Code == providerError || v.Code == Unmapped
}
