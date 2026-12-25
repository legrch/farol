package audit

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
)

// How an operation ended.
const (
	done    = "done"
	refused = "refused"
	failed  = "failed"
	unknown = "unknown"
	pending = "pending"
)

// Codes the rules give where an answer holds none that says enough.
const (
	unmapped          = "OPERATION_CODE_UNMAPPED"
	providerError     = "provider_error"
	outcomeUnknown    = "OPERATION_OUTCOME_UNKNOWN"
	resultUnconfirmed = "OPERATION_RESULT_UNCONFIRMED"
	modelUnconfirmed  = "MODEL_TERMINAL_UNCONFIRMED"
)

// outcomes is the closed vocabulary: every code and outcome kind that may be
// recorded or classified, and what each says on its own. An unlisted value is
// unknown; no suffix or substring is ever read.
var outcomes = func() map[string]string {
	all := map[string]string{}
	for outcome, list := range map[string]string{done: doneList, refused: refusedList, failed: failedList, unknown: unknownList, pending: pendingList} {
		for _, code := range strings.Fields(list) {
			all[code] = outcome
		}
	}
	return all
}()

// verdict is how one operation ended and the code that says so, "" for none.
type verdict struct{ outcome, code string }

// systemCodes are the errno codes and the abort name of the desktop, as codes of
// the vocabulary. Only a local file error is a definite failure: every
// transport, timing or abort error can follow a delivered request.
var systemCodes = map[string]string{
	"ENOENT": "OPERATION_IO_FAILED", "EACCES": "OPERATION_IO_FAILED", "EPERM": "OPERATION_IO_FAILED",
	"ECONNREFUSED": "unreachable", "ECONNRESET": "transport_closed", "EPIPE": "transport_closed",
	"ETIMEDOUT": "timeout", "AbortError": "unconfirmed", "ABORT_ERR": "unconfirmed",
}

// child is a member that is an object; anything else holds nothing.
func child(in object, key string) object {
	value, _ := members(in[key])
	return value
}

func present(raw json.RawMessage) bool { return len(raw) > 0 && !null(raw) }

// textIs reports that raw is the string value.
func textIs(raw json.RawMessage, value string) bool {
	got, ok := text(raw)
	return ok && got == value
}

// said is the code or state a member holds: its string, or for a number the
// number as written, which no code is.
func said(raw json.RawMessage) string {
	if value, ok := text(raw); ok {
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
func confirmedRead(data object) bool {
	is := func(key string, values ...string) bool {
		value, ok := text(data[key])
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
	signal, signalled := integer(data["exitSignal"], 0, 128)
	if code, exited := data["exitCode"]; exited {
		_, ok := integer(code, 0, 255)
		return ok && signalled && signal == 0
	}
	return signalled && signal >= 1
}

// result reads only closed code and state members of one answer. Unknown
// evidence dominates every terminal assertion, "ok" included, and pending
// evidence dominates them until settlement is confirmed.
func result(v object) verdict {
	failure, evidence, data := child(v, "error"), child(v, "evidence"), child(v, "data")
	attempt, setup := child(v, "connectorAttempt"), child(v, "connectorSetup")
	var errorText json.RawMessage
	if _, ok := text(v["error"]); ok {
		errorText = v["error"]
	}
	var abort json.RawMessage
	if textIs(failure["name"], "AbortError") || textIs(v["name"], "AbortError") {
		abort = []byte(`"AbortError"`)
	}
	var codes []string
	for _, raw := range []json.RawMessage{v["reason"], failure["code"], v["code"], errorText, evidence["code"], data["code"],
		child(data, "error")["code"], child(data, "failure")["code"], child(v, "failure")["code"], setup["code"], abort} {
		if !present(raw) || textIs(raw, "") {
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
		if !present(raw) || raw[0] == '{' || raw[0] == '[' {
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
		return verdict{unknown, unmapped}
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
	for _, uncertain := range []string{unknown, pending} {
		if code, ok := coded(uncertain); ok {
			return verdict{uncertain, code}
		} else if stated(uncertain) {
			return verdict{uncertain, first}
		}
	}
	// An explicit refusal or failure is kept rather than guessed from "ok".
	for _, state := range states {
		if outcome := outcomes[state]; outcome == refused || outcome == failed {
			return verdict{outcome, first}
		}
	}
	or := func(code string) string {
		if first != "" {
			return first
		}
		return code
	}
	if hasStatus && status >= 500 {
		return verdict{failed, or("HTTP_OPERATION_FAILED")}
	}
	if hasStatus && status >= 400 {
		return verdict{refused, or("HTTP_OPERATION_REJECTED")}
	}
	for _, code := range codes {
		if outcomes[code] != done {
			return verdict{outcomes[code], first}
		}
	}
	if string(v["ok"]) == "false" || present(v["error"]) {
		return verdict{unknown, or(resultUnconfirmed)}
	}
	return verdict{done, first}
}

// with is in with one member replaced.
func with(in object, key, value string) object {
	out := object{}
	for name, raw := range in {
		out[name] = raw
	}
	out[key] = []byte(value)
	return out
}

// coded is the verdict of an answer that holds a code alone.
func coded(code string) verdict { return result(object{"code": Marshal(code)}) }

// observed classifies a completed tool request without promoting the process it
// observes.
func observed(kind string, v object) verdict {
	data, evidence := child(v, "data"), child(v, "evidence")
	operation, named := text(evidence["operationId"])
	if (kind == "chatgpt.run-deep-test" || kind == "chatgpt.run-connection-test") && string(v["ok"]) == "true" &&
		textIs(evidence["kind"], "chatgpt.deep-test-result") && named && deepTestID.MatchString(operation) {
		return deepTest(evidence)
	}
	if textIs(v["status"], "ok") && kind == "computer_shell_read" && textIs(data["state"], "running") {
		return result(with(v, "data", string(encoded(with(data, "state", `"completed"`)))))
	}
	if textIs(v["status"], "ok") && kind == "computer_shell_cancel" && textIs(data["status"], "requested") {
		return result(with(v, "data", string(encoded(with(data, "status", `"completed"`)))))
	}
	return result(v)
}

// deepTest is what the evidence of a finished deep test says of it.
func deepTest(evidence object) verdict {
	raw, code := evidence["code"], ""
	if present(raw) {
		if code = said(raw); outcomes[code] == "" {
			return verdict{unknown, unmapped}
		}
	}
	state, _ := text(evidence["state"])
	switch {
	case state == "failed_before_submit" || state == "not_authenticated":
		return verdict{refused, code}
	case state == "outcome_unknown":
		return verdict{unknown, code}
	case state == "send_requested" && null(raw):
		return verdict{done, "CHATGPT_SEND_REQUESTED"}
	case state == "completed" && null(raw):
		return verdict{done, ""}
	}
	return verdict{unknown, resultUnconfirmed}
}

// classifying are the members by which a rejection says how it ended.
var classifying = []string{"state", "status", "outcome", "kind", "code", "error", "reason"}

// answered is how an action of kind ended by what it answered, value being the
// closed view of its result or, where rejected, of what it threw.
func answered(kind string, value json.RawMessage, rejected bool) verdict {
	v, _ := members(value)
	if rejected {
		if !slices.ContainsFunc(classifying, func(key string) bool { _, ok := v[key]; return ok }) {
			return coded(outcomeUnknown)
		}
		return result(with(v, "ok", "false"))
	}
	switch {
	case kind == "connection.health" && null(value):
		return coded(outcomeUnknown)
	case kind == "connection.health" && string(value) == "false":
		return coded("CONNECTION_HEALTH_FAILED")
	case kind == "chatgpt.consult.send" && textIs(v["status"], "submitted"):
		return result(with(v, "status", `"completed"`))
	}
	return observed(kind, v)
}

// streamed is how one model turn ended by the terminal frames of its stream:
// first is the closed view of the first one, nil where none arrived. More than
// one cannot confirm a completion, and nor can a stream that broke.
func streamed(first json.RawMessage, repeated, broken bool) verdict {
	out := verdict{unknown, ""}
	if first != nil {
		v, _ := members(first)
		out = result(v)
		if out.code == "" && textIs(v["outcome"], "response.failed") {
			out.code = "MODEL_RESPONSE_FAILED"
		}
	}
	if repeated || broken {
		out.outcome = unknown
		if out.code != unmapped {
			out.code = modelUnconfirmed
		}
	}
	if out.code == "" && out.outcome == unknown {
		out.code = modelUnconfirmed
	}
	return out
}

// recordable is v as a row holds it: an unlisted code is a provider's error, and
// a code that says unknown or pending overrides what was stated beside it. It
// reports a code that had no place in the vocabulary.
func recordable(v verdict, coded bool) (verdict, bool) {
	if !coded {
		return v, false
	}
	if outcomes[v.code] == "" {
		v.code = providerError
	}
	if mapped := outcomes[v.code]; mapped == unknown || mapped == pending {
		v.outcome = mapped
	}
	return v, v.code == providerError || v.code == unmapped
}
