package audit

import (
	"encoding/json"
	"regexp"
	"unicode"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

var (
	uuidPattern  = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)
	identPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
)

func parseTarget(raw json.RawMessage) (Target, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed(nil, "workspace", "workspaceIdentity", "relativePath", "command", "handle", "start") {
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
		if name, _ := fields.Text(value); name == "git" {
			command = name
		}
		out.Command = &command
	}
	return out, fields.Field(in, "workspaceIdentity", &out.WorkspaceIdentity, fields.SHA) &&
		fields.Field(in, "handle", &out.Handle, func(v json.RawMessage) (string, bool) { return fields.One(v, "unrecognized") }) &&
		fields.Field(in, "start", &out.Start, func(v json.RawMessage) (string, bool) { return fields.One(v, "unknown") })
}

func parseDiagnostic(raw json.RawMessage) (Diagnostic, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"stage", "reason"}) {
		return Diagnostic{}, false
	}
	stage, ok := fields.Text(in["stage"])
	reason, known := fields.Text(in["reason"])
	return Diagnostic{
		Stage:  stage,
		Reason: reason,
	}, ok && known && authority.SafeWorkspaceReadDiagnostic(stage, reason)
}

func parseLifecycle(raw json.RawMessage) (Lifecycle, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"id", "phase"}) {
		return Lifecycle{}, false
	}
	id, idOK := fields.Matching(in["id"], uuidPattern)
	phase, phaseOK := fields.One(in["phase"], "started", "observed")
	return Lifecycle{
		ID:    id,
		Phase: phase,
	}, idOK && phaseOK
}

func short(raw json.RawMessage) (string, bool) {
	value, ok := fields.Matching(raw, identPattern)
	return value, ok && len(value) <= 120
}

// ParseReference reads one operation reference.
func ParseReference(raw json.RawMessage) (Reference, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"owner", "operationId", "buildId", "runtimeId", "binding"}, "backendGeneration") {
		return Reference{}, false
	}
	var out Reference
	var owned, operation, build, runtime, binding bool
	out.Owner, owned = fields.One(in["owner"], "computer.process", "computer.mutation", "release")
	out.OperationID, operation = fields.Matching(in["operationId"], identPattern)
	out.BuildID, build = short(in["buildId"])
	out.RuntimeID, runtime = short(in["runtimeId"])
	out.Binding, binding = fields.One(in["binding"], "requested", "accepted")
	return out, owned && operation && build && runtime && binding && fields.Field(in, "backendGeneration", &out.BackendGeneration, short)
}

func parseTiming(raw json.RawMessage) (Timing, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"requestedAt", "startedAt", "endedAt"}) {
		return Timing{}, false
	}
	var out Timing
	out.RequestedAt, ok = fields.Count(in["requestedAt"])
	return out, ok && fields.Nullable(in["startedAt"], &out.StartedAt, fields.Count) && fields.Nullable(in["endedAt"], &out.EndedAt, fields.Count)
}

func parseExit(raw json.RawMessage) (Exit, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"kind", "value"}) {
		return Exit{}, false
	}
	kind, known := fields.One(in["kind"], "code", "signal")
	low, high := int64(0), int64(255)
	if kind == "signal" {
		low, high = 1, 128
	}
	value, within := fields.Integer(in["value"], low, high)
	return Exit{
		Kind:  kind,
		Value: value,
	}, known && within
}

func cleanup(raw json.RawMessage) (string, bool) {
	return fields.One(raw, "pending", "confirmed", "unverified")
}

func parseFacts(raw json.RawMessage) (Facts, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"rootWaited", "outputDrained", "groupCleanup", "descendantCleanup", "timedOut", "authorityLost"}, "mode") {
		return Facts{}, false
	}
	var out Facts
	if raw, exists := in["mode"]; exists {
		out.Mode, ok = fields.One(raw, "workspace", "full")
		if !ok {
			return Facts{}, false
		}
	}
	var waited, drained, group, descendant, timed, lost bool
	out.RootWaited, waited = fields.Boolean(in["rootWaited"])
	out.OutputDrained, drained = fields.Boolean(in["outputDrained"])
	out.GroupCleanup, group = cleanup(in["groupCleanup"])
	out.DescendantCleanup, descendant = cleanup(in["descendantCleanup"])
	out.TimedOut, timed = fields.Boolean(in["timedOut"])
	out.AuthorityLost, lost = fields.Boolean(in["authorityLost"])
	return out, waited && drained && group && descendant && timed && lost
}

// auditText is bounded and holds no character that could disguise it.
func auditText(raw json.RawMessage) (string, bool) {
	value, ok := fields.Text(raw)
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
	in, ok := fields.Members(raw)
	if !ok {
		return Excerpt{}, false
	}
	var out Excerpt
	out.State, ok = fields.Text(in["state"])
	switch out.State {
	case "filtered":
		return out, ok && in.Closed([]string{"state"}, "text") && fields.Field(in, "text", &out.Text, auditText)
	case "filtered-truncated":
		return out, ok && in.Closed([]string{"state", "text"}) && fields.Field(in, "text", &out.Text, auditText)
	case "withheld":
		return out, ok && in.Closed([]string{"state", "reason"}) && fields.Field(in, "reason", &out.Reason, func(v json.RawMessage) (string, bool) {
			return fields.One(v, "invalid_utf8", "source_too_large", "ambiguous_control", "inline_body", "entry_limit")
		})
	case "unavailable":
		return out, ok && in.Closed([]string{"state", "reason"}) && fields.Field(in, "reason", &out.Reason, func(v json.RawMessage) (string, bool) {
			return fields.One(v, "filter_failed", "filter_unavailable", "source_incomplete")
		})
	}
	return Excerpt{}, false
}

// ParseDetails reads the three excerpts of one process.
func ParseDetails(raw json.RawMessage) (Details, bool) {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"command", "stdout", "stderr"}) {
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
	value, _ := fields.Text(raw)
	return string(domain.ParseNativeRefusalReason(value)), true
}

var (
	firstKeys     = []string{"id", "at", "source", "kind", "target", "outcome", "code", "durationMs"}
	optionalKeys  = []string{"requestId", "readDiagnostic", "diagnosticBinding", "lifecycle"}
	executionKeys = []string{"schema", "operationRef", "subjectRef", "timing", "exit", "executionFacts"}
)

// parse reads one entry of schema 1 or 2. Anything else, an unknown schema
// included, is refused.
func parse(in fields.Object) (Entry, bool) {
	_, second := in["schema"]
	required, optional := firstKeys, optionalKeys
	if second {
		required = append(append([]string{}, firstKeys...), executionKeys...)
		optional = append(append([]string{}, optionalKeys...), "nativeRefusalReason", "auditDetails")
	}
	if !in.Closed(required, optional...) {
		return Entry{}, false
	}
	var out Entry
	var id, at, source, kind, target, outcome bool
	out.ID, id = fields.Matching(in["id"], uuidPattern)
	out.At, at = fields.Count(in["at"])
	out.Source, source = fields.One(in["source"], string(ChatGPT), string(Claude), "Setup", "You", "Updater", "Codex")
	out.Kind, kind = fields.Text(in["kind"])
	out.Target, target = parseTarget(in["target"])
	out.Outcome, outcome = fields.One(in["outcome"], "done", "refused", "failed", "unknown", "pending")
	if !id || !at || !source || !kind || !verdict.Listed(out.Kind) || !target || !outcome {
		return Entry{}, false
	}
	if !fields.Nullable(in["code"], &out.Code, func(v json.RawMessage) (string, bool) {
		value, ok := fields.Text(v)
		return value, ok && verdict.Known(value)
	}) || !fields.Nullable(in["durationMs"], &out.DurationMs, fields.Count) || (!second && out.DurationMs == nil) {
		return Entry{}, false
	}
	if !fields.Field(in, "requestId", &out.RequestID, func(v json.RawMessage) (string, bool) { return fields.Matching(v, uuidPattern) }) ||
		!fields.Field(in, "readDiagnostic", &out.ReadDiagnostic, parseDiagnostic) ||
		!fields.Field(in, "diagnosticBinding", &out.DiagnosticBinding, fields.SHA) ||
		!fields.Field(in, "lifecycle", &out.Lifecycle, parseLifecycle) {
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
	execution.Schema, schema = fields.One(in["schema"], "farol.operation/2")
	if !schema || !fields.Nullable(in["operationRef"], &execution.OperationRef, ParseReference) ||
		!fields.Nullable(in["subjectRef"], &execution.SubjectRef, ParseReference) ||
		!fields.Nullable(in["timing"], &execution.Timing, parseTiming) || !fields.Nullable(in["exit"], &execution.Exit, parseExit) ||
		!fields.Nullable(in["executionFacts"], &execution.ExecutionFacts, parseFacts) ||
		!fields.Field(in, "nativeRefusalReason", &execution.NativeRefusalReason, nativeReason) ||
		!fields.Field(in, "auditDetails", &execution.AuditDetails, ParseDetails) {
		return Entry{}, false
	}
	if execution.NativeRefusalReason != nil && (out.Code == nil || *out.Code != "PROCESS_NATIVE_REFUSED" || out.Outcome != "refused") {
		return Entry{}, false
	}
	out.Execution = execution
	return out, true
}
