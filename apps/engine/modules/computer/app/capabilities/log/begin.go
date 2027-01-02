package log

import (
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/kernel/domain/uuid"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

// Begin records that a call began.
func (j *recorder) Begin(call clientport.LogCall) func(*document.Object) {
	began := j.deps.Clock.Now()
	id, err := j.deps.IDs.NewID()
	if err != nil {
		j.lose()
		return func(*document.Object) {}
	}
	event := lifecycle{
		id:      id,
		call:    call,
		binding: j.binding,
		began:   began,
	}
	j.record(event.started(), false)
	return func(answer *document.Object) { j.record(event.observed(answer, j.deps.Clock.Now()), true) }
}

// lifecycle is one call from its beginning to its end.
type lifecycle struct {
	id      string
	call    clientport.LogCall
	binding identity.Binding
	began   time.Time
}

func (l lifecycle) started() *document.Object {
	return l.entry("started", l.began, nil, pair("stated", stated("pending", nil)))
}

func (l lifecycle) observed(answer *document.Object, now time.Time) *document.Object {
	said := pair("answered", document.New(pair("value", picked(answer, answerFields()))))
	if answer.Text("code") == capabilityport.CodeUnstarted {
		said = pair("stated", stated("refused", capabilityport.CodeUnstarted))
	}
	return l.entry("observed", now, answer, said)
}

func stated(outcome string, code any) *document.Object {
	return document.New(pair("outcome", outcome), pair("code", code))
}

// entry is one event of the call and the workspace it is about, whose name the
// log owner finds by its exact ID.
func (l lifecycle) entry(phase string, at time.Time, answer *document.Object, said document.Pair) *document.Object {
	event := []document.Pair{pair("source", l.call.Source), pair("kind", l.call.Kind), pair("target", target(l.call.Target))}
	if l.call.RequestID != "" {
		event = append(event, pair("requestId", l.call.RequestID))
	}
	if l.call.Kind == "computer_workspace_read" {
		event = append(event, diagnosed(answer.At("refusal"))...)
	}
	event = append(event, pair("at", float64(at.UnixMilli())), pair("durationMs", float64(max(0, at.Sub(l.began).Round(time.Millisecond).Milliseconds()))),
		said, pair("lifecycle", document.New(pair("id", l.id), pair("phase", phase))))
	if l.call.OperationID != "" || l.call.SubjectID != "" {
		event = append(event, pair("execution", document.New(pair("operationRef", l.reference(l.call.OperationID)),
			pair("subjectRef", l.reference(l.call.SubjectID)), pair("requestedAt", float64(l.began.UnixMilli())))))
		if reason := answer.Text("nativeRefusalReason"); domain.NativeRefusalReason(reason).Valid() {
			event = append(event, pair("reason", reason))
		}
	}
	var entry []document.Pair
	if id := l.call.Target.WorkspaceID; id != "" {
		entry = append(entry, pair("workspaceId", identified(id)))
	}
	return document.New(append(entry, pair("event", document.New(event...)))...)
}

func (l lifecycle) reference(id string) any {
	if id == "" {
		return nil
	}
	return document.New(pair("owner", "computer.process"), pair("operationId", id), pair("buildId", l.binding.BuildID),
		pair("runtimeId", l.binding.RuntimeID), pair("backendGeneration", l.binding.BackendGeneration), pair("binding", "requested"))
}

// identifierUnits bounds the workspace ID that a record carries.
const identifierUnits = 16384

func identified(id string) string {
	if !utf8.ValidString(id) || document.Units(id) > identifierUnits {
		return "[unrepresentable]"
	}
	return id
}

// target says of a command only whether it was Git.
func target(from clientport.JournalTarget) *document.Object {
	var pairs []document.Pair
	if from.RelativePath != "" {
		pairs = append(pairs, pair("relativePath", audit.Path(from.RelativePath)))
	}
	switch from.Command {
	case "":
	case "git":
		pairs = append(pairs, pair("command", "git"))
	default:
		pairs = append(pairs, pair("command", "other"))
	}
	if from.Unstarted {
		pairs = append(pairs, pair("handle", "unrecognized"), pair("start", "unknown"))
	}
	return document.New(pairs...)
}

// diagnosed is what the log keeps to explain a read that a path refused.
func diagnosed(refusal *document.Object) []document.Pair {
	stage, reason, binding := refusal.Text("stage"), refusal.Text("reason"), refusal.Text("diagnosticBinding")
	if !authority.SafeWorkspaceReadDiagnostic(stage, reason) || !digest.Valid(binding) {
		return nil
	}
	return []document.Pair{pair("readDiagnostic", document.New(pair("stage", stage), pair("reason", reason))), pair("diagnosticBinding", binding)}
}

// The closed view of an answer: only the members that the log owner's rules
// read, and in them only closed words. It decides nothing. Messages, bodies,
// names and any other text stay in this process.

// closer gives the closed value of a member, false for one that is left out.
type closer func(any) (any, bool)

type field struct {
	name  string
	close closer
}

// picked is the named members of an object.
func picked(from *document.Object, fields []field) *document.Object {
	var pairs []document.Pair
	for _, field := range fields {
		if value, present := from.Member(field.name); present {
			if closed, kept := field.close(value); kept {
				pairs = append(pairs, pair(field.name, closed))
			}
		}
	}
	return document.New(pairs...)
}

func only(fields ...field) closer {
	return func(value any) (any, bool) {
		object, ok := value.(*document.Object)
		if !ok {
			return nil, false
		}
		return picked(object, fields), true
	}
}

// other stands for every value that is no closed word: nothing maps it.
const other = "?"

func closed(value any) string {
	text, ok := value.(string)
	if !ok {
		return other
	}
	switch text {
	// Words the owner compares that are not codes of the vocabulary.
	case "", "ENOENT", "EACCES", "EPERM", "ECONNREFUSED", "ECONNRESET", "EPIPE", "ETIMEDOUT", "AbortError", "ABORT_ERR",
		"chatgpt.deep-test-result", "completed", "confirmed", "connector.polling", "exited", "failed_before_submit", "not_authenticated",
		"outcome_unknown", "requested", "running", "send_requested", "submitted", "terminal", "unverified":
		return text
	}
	if verdict.Known(text) {
		return text
	}
	return other
}

// code takes any value but a closed word for one unknown code.
func code(value any) (any, bool) {
	if value == nil {
		return nil, true
	}
	return closed(value), true
}

// state takes an object for no state at all; a number may be an HTTP status.
func state(value any) (any, bool) {
	switch value.(type) {
	case nil, *document.Object, []any:
		return nil, true
	case float64:
		return value, true
	}
	return closed(value), true
}

func proven(value any) (any, bool) {
	return value == true, true
}

func number(value any) (any, bool) {
	if _, ok := value.(float64); ok {
		return value, true
	}
	return other, true
}

func aborted(value any) (any, bool) {
	return value, value == "AbortError"
}

func flag(value any) (any, bool) {
	_, ok := value.(bool)
	return value, ok
}

func operation(value any) (any, bool) {
	text, ok := value.(string)
	return value, ok && uuid.V4(text)
}

// failed is an error, whose presence counts whatever it holds.
func failed(value any) (any, bool) {
	switch typed := value.(type) {
	case nil:
		return nil, true
	case string:
		return closed(typed), true
	case *document.Object:
		return picked(typed, []field{{"code", code}, {"kind", state}, {"state", state}, {"outcome", state}, {"name", aborted}}), true
	}
	return document.New(), true
}

func answerFields() []field {
	coded := only(field{"code", code})
	return []field{
		{"reason", code}, {"code", code}, {"error", failed},
		{"evidence", only(field{"code", code}, field{"state", state}, field{"outcome", state}, field{"phase", state}, field{"kind", state}, field{"operationId", operation})},
		{"data", only(field{"code", code}, field{"status", state}, field{"state", state}, field{"phase", state}, field{"outcome", state},
			field{"error", coded}, field{"failure", coded}, field{"rootState", state}, field{"supervisorState", state},
			field{"groupCleanup", state}, field{"descendantCleanup", state}, field{"rootWaited", proven}, field{"outputDrained", proven},
			field{"exitCode", number}, field{"exitSignal", number})},
		{"failure", coded}, {"connectorSetup", only(field{"code", code}, field{"state", state})}, {"connectorAttempt", only(field{"outcome", state})},
		{"name", aborted}, {"status", state}, {"state", state}, {"phase", state}, {"outcome", state}, {"kind", state}, {"ok", flag},
	}
}
