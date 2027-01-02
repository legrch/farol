package audit

import (
	"encoding/json"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/verdict"
)

const (
	executionSchema = "farol.operation/2"
	unparsedKind    = "unparsed"
)

// Observation is what one event of a sender comes to: its row where it fits the
// schema, and what it adds to the counts whether or not the row is kept.
type Observation struct {
	Row Entry
	// Kind is a kind of the vocabulary, or "unparsed".
	Kind string
	// Unmapped is a code the vocabulary has no place for.
	Unmapped bool
	// Uncertain is a row of an operation whose outcome is not known, so that
	// losing it loses the only record of it.
	Uncertain bool
}

// Event is one event of a sender in this process that states itself how its
// operation ended and names no workspace.
type Event struct {
	At         int64      `json:"at"`
	DurationMs int64      `json:"durationMs"`
	Source     string     `json:"source"`
	Kind       string     `json:"kind"`
	Target     struct{}   `json:"target"`
	Lifecycle  *Lifecycle `json:"lifecycle,omitempty"`
	Stated     Statement  `json:"stated"`
}

// Statement is how the sender says the operation ended.
type Statement struct {
	Outcome string  `json:"outcome"`
	Code    *string `json:"code"`
}

// What became of one entry of an append.
const (
	AppendKept    = "kept"
	AppendRefused = "refused"
	AppendUnknown = "unknown"
)

// Item is one event a writer recorded and the workspace identifier its caller
// used, nil where the operation named none.
type Item struct {
	// Client is fixed by the engine for an attached writer. Only the desktop has none.
	Client    *identity.Client
	Event     []byte
	Workspace *string
}

// Admits checks a parsed row against the trusted side of the pipe.
func (i Item) Admits(entry Entry) bool {
	if entry.Kind == "computer.process.terminal" {
		return false
	}
	if i.Client == nil {
		return true
	}
	source := SourceOf(*i.Client)
	return source != "" && entry.Source == string(source)
}

// Own is what a row of the engine's own says. Code is empty where there is none.
type Own struct {
	Source    string
	Kind      string
	Outcome   string
	Code      string
	Took      time.Duration
	Lifecycle *Lifecycle
}

// Event is the event of the row, made at a time.
func (o Own) Event(at time.Time) Event {
	milliseconds := max(o.Took.Round(time.Millisecond).Milliseconds(), 0)
	event := Event{
		At:         at.UnixMilli(),
		DurationMs: milliseconds,
		Source:     o.Source,
		Kind:       o.Kind,
		Stated:     Statement{Outcome: o.Outcome},
		Lifecycle:  o.Lifecycle,
	}
	if o.Code != "" {
		event.Stated.Code = &o.Code
	}
	return event
}

// codexSource is who a row about a check of Codex says it is of.
const codexSource = "Codex"

// CodexRefusal is the row of a schema proof of the chosen Codex that refused
// with code, after a check that took so long. Its kind names the proof.
func CodexRefusal(proof, code string, took time.Duration) Own {
	return Own{
		Source:  codexSource,
		Kind:    "host.codex-" + proof + "-schema",
		Outcome: verdict.SchemaRefused(code),
		Code:    code,
		Took:    took,
	}
}

// NamesRejection reports whether kind is what a rejection can be named by: a
// kind of the vocabulary, or "unparsed".
func NamesRejection(kind string) bool {
	return kind == unparsedKind || verdict.Listed(kind)
}

// Observed reads one event of a sender and makes its row, under the new
// identifier id. The sender says what happened; what the row then says of it is
// decided here. workspace is the identifier the caller used, matched exactly
// against the owner's index, and nil where the operation had none.
func Observed(raw []byte, workspace *string, labels []Label, id string) (Observation, bool) {
	// An event that cannot be read may have been of anything.
	out := Observation{
		Kind:      unparsedKind,
		Uncertain: true,
	}
	in, ok := fields.Members(raw)
	if !ok {
		return out, false
	}
	kind, _ := fields.Text(in["kind"])
	if verdict.Listed(kind) {
		out.Kind = kind
	}
	said, hasCode, ok := verdict.Ended(kind, in)
	if !ok {
		return out, false
	}
	said, out.Unmapped = verdict.Recordable(said, hasCode)
	out.Uncertain = said.Outcome == verdict.Unknown || said.Outcome == verdict.Pending
	if !in.Closed([]string{"at", "durationMs", "source", "kind", "target"}, "requestId", "readDiagnostic", "diagnosticBinding",
		"lifecycle", "execution", "reason", "stated", "answered", "thrown") {
		return out, false
	}
	row := fields.Object{
		"id":      fields.Marshal(id),
		"outcome": fields.Marshal(said.Outcome),
		"code":    []byte("null"),
	}
	if hasCode {
		row["code"] = fields.Marshal(said.Code)
	}
	for _, key := range []string{"at", "durationMs", "source", "kind", "target", "requestId", "lifecycle"} {
		if value, there := in[key]; there {
			row[key] = value
		}
	}
	// Only the original read's own refusal carries its diagnostic.
	if kind == "computer_workspace_read" && fields.Present(in["requestId"]) && said.Outcome == verdict.Refused && said.Code == "WORKSPACE_PATH_REFUSED" &&
		fields.Present(in["readDiagnostic"]) && fields.Present(in["diagnosticBinding"]) {
		row["readDiagnostic"], row["diagnosticBinding"] = in["readDiagnostic"], in["diagnosticBinding"]
	}
	if execution, there := in["execution"]; there {
		if !executed(row, execution, said, in["reason"]) {
			return out, false
		}
	}
	entry, ok := resolved(row, workspace, labels)
	if !ok {
		return out, false
	}
	accept(entry)
	out.Row = entry
	return out, true
}

// executed adds what schema 2 holds of a command's event: its references, when
// it was requested and, for a native refusal, the closed class of its reason.
func executed(row fields.Object, raw json.RawMessage, said verdict.Verdict, reason json.RawMessage) bool {
	in, ok := fields.Members(raw)
	if !ok || !in.Closed([]string{"operationRef", "subjectRef", "requestedAt"}) {
		return false
	}
	row["schema"] = fields.Marshal(executionSchema)
	row["operationRef"], row["subjectRef"] = in["operationRef"], in["subjectRef"]
	row["timing"] = fields.Encoded(fields.Object{
		"requestedAt": in["requestedAt"],
		"startedAt":   []byte("null"),
		"endedAt":     []byte("null"),
	})
	row["exit"], row["executionFacts"] = []byte("null"), []byte("null")
	if said.Code == "PROCESS_NATIVE_REFUSED" && said.Outcome == verdict.Refused {
		class, _ := nativeReason(reason)
		row["nativeRefusalReason"] = fields.Marshal(class)
	}
	return true
}
