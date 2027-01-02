package audit

import (
	"encoding/json"
	"unicode"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func parseTarget(raw json.RawMessage) (Target, bool) {
	in, ok := members(raw)
	if !ok || !in.closed(nil, "workspace", "workspaceIdentity", "relativePath", "command", "handle", "start") {
		return Target{}, false
	}
	var out Target
	if value, present := in["workspace"]; present {
		label := ownerText(value, labelLimit, false)
		out.Workspace = &label
	}
	if value, present := in["relativePath"]; present {
		relative := ownerText(value, pathLimit, true)
		out.RelativePath = &relative
	}
	// Command text is never retained, including when reading older records.
	if value, present := in["command"]; present {
		command := "other"
		if name, _ := text(value); name == "git" {
			command = name
		}
		out.Command = &command
	}
	return out, field(in, "workspaceIdentity", &out.WorkspaceIdentity, sha) &&
		field(in, "handle", &out.Handle, func(v json.RawMessage) (string, bool) { return one(v, "unrecognized") }) &&
		field(in, "start", &out.Start, func(v json.RawMessage) (string, bool) { return one(v, "unknown") })
}

func parseDiagnostic(raw json.RawMessage) (Diagnostic, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"stage", "reason"}) {
		return Diagnostic{}, false
	}
	stage, ok := text(in["stage"])
	reason, known := text(in["reason"])
	return Diagnostic{
		Stage:  stage,
		Reason: reason,
	}, ok && known && authority.SafeWorkspaceReadDiagnostic(stage, reason)
}

func parseLifecycle(raw json.RawMessage) (Lifecycle, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"id", "phase"}) {
		return Lifecycle{}, false
	}
	id, idOK := matching(in["id"], uuidPattern)
	phase, phaseOK := one(in["phase"], "started", "observed")
	return Lifecycle{
		ID:    id,
		Phase: phase,
	}, idOK && phaseOK
}

func short(raw json.RawMessage) (string, bool) {
	value, ok := matching(raw, identPattern)
	return value, ok && len(value) <= 120
}

// ParseReference reads one operation reference.
func ParseReference(raw json.RawMessage) (Reference, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"owner", "operationId", "buildId", "runtimeId", "binding"}, "backendGeneration") {
		return Reference{}, false
	}
	var out Reference
	var owned, operation, build, runtime, binding bool
	out.Owner, owned = one(in["owner"], "computer.process", "computer.mutation", "release")
	out.OperationID, operation = matching(in["operationId"], identPattern)
	out.BuildID, build = short(in["buildId"])
	out.RuntimeID, runtime = short(in["runtimeId"])
	out.Binding, binding = one(in["binding"], "requested", "accepted")
	return out, owned && operation && build && runtime && binding && field(in, "backendGeneration", &out.BackendGeneration, short)
}

func parseTiming(raw json.RawMessage) (Timing, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"requestedAt", "startedAt", "endedAt"}) {
		return Timing{}, false
	}
	var out Timing
	out.RequestedAt, ok = count(in["requestedAt"])
	return out, ok && nullable(in["startedAt"], &out.StartedAt, count) && nullable(in["endedAt"], &out.EndedAt, count)
}

func parseExit(raw json.RawMessage) (Exit, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"kind", "value"}) {
		return Exit{}, false
	}
	kind, known := one(in["kind"], "code", "signal")
	low, high := int64(0), int64(255)
	if kind == "signal" {
		low, high = 1, 128
	}
	value, within := integer(in["value"], low, high)
	return Exit{
		Kind:  kind,
		Value: value,
	}, known && within
}

func cleanup(raw json.RawMessage) (string, bool) {
	return one(raw, "pending", "confirmed", "unverified")
}

func parseFacts(raw json.RawMessage) (Facts, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"rootWaited", "outputDrained", "groupCleanup", "descendantCleanup", "timedOut", "authorityLost"}, "mode") {
		return Facts{}, false
	}
	var out Facts
	if raw, exists := in["mode"]; exists {
		out.Mode, ok = one(raw, "workspace", "full")
		if !ok {
			return Facts{}, false
		}
	}
	var waited, drained, group, descendant, timed, lost bool
	out.RootWaited, waited = boolean(in["rootWaited"])
	out.OutputDrained, drained = boolean(in["outputDrained"])
	out.GroupCleanup, group = cleanup(in["groupCleanup"])
	out.DescendantCleanup, descendant = cleanup(in["descendantCleanup"])
	out.TimedOut, timed = boolean(in["timedOut"])
	out.AuthorityLost, lost = boolean(in["authorityLost"])
	return out, waited && drained && group && descendant && timed && lost
}

// auditText is bounded and holds no character that could disguise it.
func auditText(raw json.RawMessage) (string, bool) {
	value, ok := text(raw)
	if !ok || units(value) > 2048 || len(value) > 2048 {
		return "", false
	}
	for _, r := range value {
		if r != '\n' && r != '\t' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return "", false
		}
	}
	return value, true
}

func parseExcerpt(raw json.RawMessage) (Excerpt, bool) {
	in, ok := members(raw)
	if !ok {
		return Excerpt{}, false
	}
	var out Excerpt
	out.State, ok = text(in["state"])
	switch out.State {
	case "filtered":
		return out, ok && in.closed([]string{"state"}, "text") && field(in, "text", &out.Text, auditText)
	case "filtered-truncated":
		return out, ok && in.closed([]string{"state", "text"}) && field(in, "text", &out.Text, auditText)
	case "withheld":
		return out, ok && in.closed([]string{"state", "reason"}) && field(in, "reason", &out.Reason, func(v json.RawMessage) (string, bool) {
			return one(v, "invalid_utf8", "source_too_large", "ambiguous_control", "inline_body", "entry_limit")
		})
	case "unavailable":
		return out, ok && in.closed([]string{"state", "reason"}) && field(in, "reason", &out.Reason, func(v json.RawMessage) (string, bool) {
			return one(v, "filter_failed", "filter_unavailable", "source_incomplete")
		})
	}
	return Excerpt{}, false
}

// ParseDetails reads the three excerpts of one process.
func ParseDetails(raw json.RawMessage) (Details, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"command", "stdout", "stderr"}) {
		return Details{}, false
	}
	var out Details
	var command, stdout, stderr bool
	out.Command, command = parseExcerpt(in["command"])
	out.Stdout, stdout = parseExcerpt(in["stdout"])
	out.Stderr, stderr = parseExcerpt(in["stderr"])
	return out, command && stdout && stderr
}

func nativeReason(raw json.RawMessage) (string, bool) {
	value, _ := text(raw)
	return string(domain.ParseNativeRefusalReason(value)), true
}

var (
	firstKeys     = []string{"id", "at", "source", "kind", "target", "outcome", "code", "durationMs"}
	optionalKeys  = []string{"requestId", "readDiagnostic", "diagnosticBinding", "lifecycle"}
	executionKeys = []string{"schema", "operationRef", "subjectRef", "timing", "exit", "executionFacts"}
)

// parse reads one entry of schema 1 or 2. Anything else, an unknown schema
// included, is refused.
func parse(in object) (Entry, bool) {
	_, second := in["schema"]
	required, optional := firstKeys, optionalKeys
	if second {
		required = append(append([]string{}, firstKeys...), executionKeys...)
		optional = append(append([]string{}, optionalKeys...), "nativeRefusalReason", "auditDetails")
	}
	if !in.closed(required, optional...) {
		return Entry{}, false
	}
	var out Entry
	var id, at, source, kind, target, outcome bool
	out.ID, id = matching(in["id"], uuidPattern)
	out.At, at = count(in["at"])
	out.Source, source = one(in["source"], string(ChatGPT), string(Claude), "Setup", "You", "Updater", "Codex")
	out.Kind, kind = text(in["kind"])
	out.Target, target = parseTarget(in["target"])
	out.Outcome, outcome = one(in["outcome"], "done", "refused", "failed", "unknown", "pending")
	if !id || !at || !source || !kind || !kinds[out.Kind] || !target || !outcome {
		return Entry{}, false
	}
	if !nullable(in["code"], &out.Code, func(v json.RawMessage) (string, bool) {
		value, ok := text(v)
		return value, ok && outcomes[value] != ""
	}) || !nullable(in["durationMs"], &out.DurationMs, count) || (!second && out.DurationMs == nil) {
		return Entry{}, false
	}
	if !field(in, "requestId", &out.RequestID, func(v json.RawMessage) (string, bool) { return matching(v, uuidPattern) }) ||
		!field(in, "readDiagnostic", &out.ReadDiagnostic, parseDiagnostic) ||
		!field(in, "diagnosticBinding", &out.DiagnosticBinding, sha) ||
		!field(in, "lifecycle", &out.Lifecycle, parseLifecycle) {
		return Entry{}, false
	}
	if (out.ReadDiagnostic != nil || out.DiagnosticBinding != nil) && (out.ReadDiagnostic == nil || out.DiagnosticBinding == nil ||
		out.Kind != "computer_workspace_read" || out.Outcome != "refused" || out.Code == nil || *out.Code != "WORKSPACE_PATH_REFUSED" || out.RequestID == nil) {
		return Entry{}, false
	}
	if !second {
		return out, true
	}
	execution := &Execution{}
	var schema bool
	execution.Schema, schema = one(in["schema"], "farol.operation/2")
	if !schema || !nullable(in["operationRef"], &execution.OperationRef, ParseReference) ||
		!nullable(in["subjectRef"], &execution.SubjectRef, ParseReference) ||
		!nullable(in["timing"], &execution.Timing, parseTiming) || !nullable(in["exit"], &execution.Exit, parseExit) ||
		!nullable(in["executionFacts"], &execution.ExecutionFacts, parseFacts) ||
		!field(in, "nativeRefusalReason", &execution.NativeRefusalReason, nativeReason) ||
		!field(in, "auditDetails", &execution.AuditDetails, ParseDetails) {
		return Entry{}, false
	}
	if execution.NativeRefusalReason != nil && (out.Code == nil || *out.Code != "PROCESS_NATIVE_REFUSED" || out.Outcome != "refused") {
		return Entry{}, false
	}
	out.Execution = execution
	return out, true
}
