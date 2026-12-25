package audit

import (
	"encoding/json"
	"regexp"
	"slices"
)

var deepTestID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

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

// ended is what one event says of how its operation ended. Exactly one of the
// four is there: what the sender states, what the action answered or threw, that
// it threw before it answered at all, or the terminal frames of a model stream.
func ended(kind string, in object) (verdict, bool, bool) {
	said := 0
	for _, key := range []string{"stated", "answered", "thrown", "stream"} {
		if _, ok := in[key]; ok {
			said++
		}
	}
	if said != 1 {
		return verdict{}, false, false
	}
	if raw, ok := in["stated"]; ok {
		stated, valid := members(raw)
		outcome, known := one(stated["outcome"], done, refused, failed, unknown, pending)
		code, texted := text(stated["code"])
		if !valid || !known || !stated.closed([]string{"outcome", "code"}) || (!texted && !null(stated["code"])) {
			return verdict{}, false, false
		}
		return verdict{outcome, code}, texted, true
	}
	var out verdict
	if raw, ok := in["answered"]; ok {
		answer, valid := members(raw)
		rejected, flagged := false, true
		if value, there := answer["rejected"]; there {
			rejected, flagged = boolean(value)
		}
		if !valid || !flagged || !answer.closed([]string{"value"}, "rejected") {
			return verdict{}, false, false
		}
		out = answered(kind, answer["value"], rejected)
	} else if raw, ok := in["thrown"]; ok {
		if string(raw) != "true" {
			return verdict{}, false, false
		}
		out = coded("OPERATION_SYNC_THROW")
	} else {
		stream, valid := members(in["stream"])
		repeated, a := boolean(stream["repeated"])
		broken, b := boolean(stream["broken"])
		if !valid || !a || !b || !stream.closed([]string{"repeated", "broken"}, "first") {
			return verdict{}, false, false
		}
		out = streamed(stream["first"], repeated, broken)
	}
	return out, out.code != "", true
}

// NamesRejection reports whether kind is what a rejection can be named by: a
// kind of the vocabulary, or "unparsed".
func NamesRejection(kind string) bool { return kind == unparsedKind || kinds[kind] }

// Observed reads one event of a sender and makes its row, under the new
// identifier id. The sender says what happened; what the row then says of it is
// decided here. workspace is the identifier the caller used, matched exactly
// against the owner's index, and nil where the operation had none.
func Observed(raw []byte, workspace *string, labels []Label, id string) (Observation, bool) {
	// An event that cannot be read may have been of anything.
	out := Observation{Kind: unparsedKind, Uncertain: true}
	in, ok := members(raw)
	if !ok {
		return out, false
	}
	kind, _ := text(in["kind"])
	if kinds[kind] {
		out.Kind = kind
	}
	said, hasCode, ok := ended(kind, in)
	if !ok {
		return out, false
	}
	said, out.Unmapped = recordable(said, hasCode)
	out.Uncertain = said.outcome == unknown || said.outcome == pending
	if !in.closed([]string{"at", "durationMs", "source", "kind", "target"}, "requestId", "readDiagnostic", "diagnosticBinding",
		"lifecycle", "execution", "reason", "stated", "answered", "thrown", "stream") {
		return out, false
	}
	row := object{"id": Marshal(id), "outcome": Marshal(said.outcome), "code": []byte("null")}
	if hasCode {
		row["code"] = Marshal(said.code)
	}
	for _, key := range []string{"at", "durationMs", "source", "kind", "target", "requestId", "lifecycle"} {
		if value, there := in[key]; there {
			row[key] = value
		}
	}
	// Only the original read's own refusal carries its diagnostic.
	if kind == "computer_workspace_read" && present(in["requestId"]) && said.outcome == refused && said.code == "WORKSPACE_PATH_REFUSED" &&
		present(in["readDiagnostic"]) && present(in["diagnosticBinding"]) {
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
func executed(row object, raw json.RawMessage, said verdict, reason json.RawMessage) bool {
	in, ok := members(raw)
	if !ok || !in.closed([]string{"operationRef", "subjectRef", "requestedAt"}) {
		return false
	}
	row["schema"] = Marshal(executionSchema)
	row["operationRef"], row["subjectRef"] = in["operationRef"], in["subjectRef"]
	row["timing"] = encoded(object{"requestedAt": in["requestedAt"], "startedAt": []byte("null"), "endedAt": []byte("null")})
	row["exit"], row["executionFacts"] = []byte("null"), []byte("null")
	if said.code == "PROCESS_NATIVE_REFUSED" && said.outcome == refused {
		class, ok := text(reason)
		if !ok || !slices.Contains(nativeReasons, class) {
			class = "unclassified"
		}
		row["nativeRefusalReason"] = Marshal(class)
	}
	return true
}
