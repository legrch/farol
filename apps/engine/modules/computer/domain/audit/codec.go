package audit

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

const safeInteger = 1<<53 - 1

var (
	uuidPattern  = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)
	identPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	kinds        = set(kindList)
)

func set(list string) map[string]bool {
	values := map[string]bool{}
	for _, value := range strings.Fields(list) {
		values[value] = true
	}
	return values
}

// object is a JSON object whose keys are read one by one: a stored shape is
// closed, and a key present with null differs from an absent one.
type object map[string]json.RawMessage

func members(raw json.RawMessage) (object, bool) {
	var value object
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, false
	}
	return value, true
}

// closed reports that every required key is present and no other than these and
// the optional ones.
func (o object) closed(required []string, optional ...string) bool {
	found := 0
	for _, key := range required {
		if _, ok := o[key]; !ok {
			return false
		}
		found++
	}
	for _, key := range optional {
		if _, ok := o[key]; ok {
			found++
		}
	}
	return found == len(o)
}

func null(raw json.RawMessage) bool { return string(raw) == "null" }

func text(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

func boolean(raw json.RawMessage) (bool, bool) {
	switch string(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// integer is a whole number a double holds exactly.
func integer(raw json.RawMessage, low, high int64) (int64, bool) {
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || value != math.Trunc(value) || value < float64(low) || value > float64(high) {
		return 0, false
	}
	return int64(value), true
}

func count(raw json.RawMessage) (int64, bool) { return integer(raw, 0, safeInteger) }

func one(raw json.RawMessage, values ...string) (string, bool) {
	value, ok := text(raw)
	if !ok {
		return "", false
	}
	for _, allowed := range values {
		if value == allowed {
			return value, true
		}
	}
	return "", false
}

func matching(raw json.RawMessage, pattern *regexp.Regexp) (string, bool) {
	value, ok := text(raw)
	return value, ok && pattern.MatchString(value)
}

// sha reads a text that is a SHA-256 digest.
func sha(raw json.RawMessage) (string, bool) {
	value, ok := text(raw)
	return value, ok && digest.Valid(value)
}

// field reads an optional key into out, and fails only for a present one that
// does not parse.
func field[T any](o object, key string, out **T, parse func(json.RawMessage) (T, bool)) bool {
	raw, present := o[key]
	if !present {
		return true
	}
	value, ok := parse(raw)
	if ok {
		*out = &value
	}
	return ok
}

// nullable reads a required key that may be null.
func nullable[T any](raw json.RawMessage, out **T, parse func(json.RawMessage) (T, bool)) bool {
	if null(raw) {
		return true
	}
	value, ok := parse(raw)
	if ok {
		*out = &value
	}
	return ok
}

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
	var reasons []string
	switch stage {
	case "policy":
		reasons = []string{"policy_denied"}
	case "root":
		reasons = []string{"unsafe_root", "os_permission_denied"}
	case "ancestor":
		reasons = []string{"link_not_supported", "os_permission_denied"}
	case "target":
		reasons = []string{"link_not_supported", "hardlink_not_supported", "os_permission_denied"}
	}
	reason, known := one(in["reason"], reasons...)
	return Diagnostic{Stage: stage, Reason: reason}, ok && known
}

func parseLifecycle(raw json.RawMessage) (Lifecycle, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"id", "phase"}) {
		return Lifecycle{}, false
	}
	id, idOK := matching(in["id"], uuidPattern)
	phase, phaseOK := one(in["phase"], "started", "observed")
	return Lifecycle{ID: id, Phase: phase}, idOK && phaseOK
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
	return Exit{Kind: kind, Value: value}, known && within
}

func cleanup(raw json.RawMessage) (string, bool) {
	return one(raw, "pending", "confirmed", "unverified")
}

func parseFacts(raw json.RawMessage) (Facts, bool) {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"rootWaited", "outputDrained", "groupCleanup", "descendantCleanup", "timedOut", "authorityLost"}) {
		return Facts{}, false
	}
	var out Facts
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

var nativeReasons = []string{"admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity",
	"cwd_fence", "directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified"}

// NativeReason says that a value is one of the closed native reasons.
func NativeReason(value string) bool { return slices.Contains(nativeReasons, value) }

func nativeReason(raw json.RawMessage) (string, bool) {
	if value, ok := one(raw, nativeReasons...); ok {
		return value, true
	}
	return "unclassified", true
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
	out.Source, source = one(in["source"], "ChatGPT", "Setup", "You", "Updater", "Codex")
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

// Stored reads one line of a segment. The workspace shown is the label its
// identity has now; a line whose identity no label proves keeps neither a name
// nor a path.
func Stored(line []byte, labels []Label) (Entry, bool) {
	in, ok := members(line)
	if !ok {
		return Entry{}, false
	}
	target, ok := members(in["target"])
	if !ok {
		return Entry{}, false
	}
	identity, _ := text(target["workspaceIdentity"])
	label, found := match(labels, func(l Label) bool { return identity != "" && identity == Identity(l.WorkspaceID) })
	_, supplied := target["workspace"]
	relative, path := target["relativePath"]
	delete(target, "workspace")
	delete(target, "workspaceIdentity")
	delete(target, "relativePath")
	if supplied {
		name := unknownWorkspace
		if found {
			name = label.Label
		}
		target["workspace"] = Marshal(name)
	}
	if found {
		target["workspaceIdentity"] = Marshal(identity)
		if path {
			target["relativePath"] = relative
		}
	}
	in["target"] = encoded(target)
	return parse(readable(in))
}

// Recorded reads one row that names no workspace: workspace is the identifier
// the caller used, matched exactly against the owner's index, and nil where the
// operation had none.
func Recorded(raw []byte, workspace *string, labels []Label) (Entry, bool) {
	in, ok := members(raw)
	if !ok {
		return Entry{}, false
	}
	entry, ok := resolved(in, workspace, labels)
	accept(entry)
	return entry, ok
}

// resolved is Recorded of a row's members, before the start binding.
func resolved(in object, workspace *string, labels []Label) (Entry, bool) {
	target, ok := members(in["target"])
	if !ok || target["workspace"] != nil || target["workspaceIdentity"] != nil {
		return Entry{}, false
	}
	relative, path := target["relativePath"]
	delete(target, "relativePath")
	if workspace != nil {
		label, found := match(labels, func(l Label) bool { return l.WorkspaceID == *workspace })
		name := unknownWorkspace
		if found {
			name = label.Label
			target["workspaceIdentity"] = Marshal(Identity(label.WorkspaceID))
			if path {
				target["relativePath"] = relative
			}
		}
		target["workspace"] = Marshal(name)
	}
	in["target"] = encoded(target)
	return parse(in)
}

// accept binds a confirmed start of a command to its operation: until then the
// reference is only the one its caller asked for.
func accept(entry Entry) {
	if entry.Execution != nil && entry.Kind == "computer_shell_start" && entry.Outcome == "done" && entry.OperationRef != nil {
		entry.OperationRef.Binding = "accepted"
	}
}

// encoded is an object of raw members, which the parser reads key by key, so
// their order is free.
func encoded(o object) json.RawMessage {
	raw, err := json.Marshal(o)
	if err != nil {
		return nil
	}
	return raw
}

// Time is when the entry of one stored line was recorded, whatever workspace it
// names now. Retention reads nothing else of a line.
func Time(line []byte) (int64, bool) {
	in, ok := members(line)
	if !ok {
		return 0, false
	}
	entry, ok := parse(readable(in))
	return entry.At, ok
}

// StoredLabel is one label of the owner index file; a value that is not text is
// shown as unrepresentable.
func StoredLabel(id string, value []byte) (Label, bool) {
	label, ok := NewLabel(id, "")
	label.Label = ownerText(value, labelLimit, false)
	return label, ok
}
