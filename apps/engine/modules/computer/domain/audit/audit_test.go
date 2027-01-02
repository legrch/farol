package audit

import (
	"encoding/json"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/fields"
)

func TestALineHoldsTheBytesTheFirstWriterWrote(t *testing.T) {
	code, ms := "OPERATION_IO_FAILED", int64(3)
	entry := Entry{
		ID:         "i",
		At:         5,
		Source:     "You",
		Kind:       "general.update",
		Outcome:    "failed",
		Code:       &code,
		DurationMs: &ms,
	}
	want := `{"id":"i","at":5,"source":"You","kind":"general.update","target":{},"outcome":"failed","code":"OPERATION_IO_FAILED","durationMs":3}` + "\n"
	if got := string(Line(entry)); got != want {
		t.Fatalf("line %q", got)
	}
	name := "a<b>&c"
	entry = Entry{
		ID:        "i",
		Source:    "You",
		Kind:      "k",
		Target:    Target{Workspace: &name},
		Outcome:   "done",
		Execution: &Execution{Schema: "farol.operation/2"},
	}
	want = `{"id":"i","at":0,"source":"You","kind":"k","target":{"workspace":"a<b>&c"},"outcome":"done","code":null,"durationMs":null,"schema":"farol.operation/2","operationRef":null,"subjectRef":null,"timing":null,"exit":null,"executionFacts":null}` + "\n"
	if got := string(Line(entry)); got != want {
		t.Fatalf("execution line %q", got)
	}
}

func valid() map[string]any {
	return map[string]any{
		"id":         identifier,
		"at":         1,
		"source":     "You",
		"kind":       "general.update",
		"target":     map[string]any{},
		"outcome":    "done",
		"code":       nil,
		"durationMs": 1,
	}
}

func execution() map[string]any {
	in := valid()
	maps := map[string]any{
		"schema":         "farol.operation/2",
		"operationRef":   nil,
		"subjectRef":     nil,
		"timing":         nil,
		"exit":           nil,
		"executionFacts": nil,
	}
	for key, value := range maps {
		in[key] = value
	}
	return in
}

func stored(t *testing.T, in map[string]any) (Entry, bool) {
	t.Helper()
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return Stored(raw, nil)
}

// Recorded reads one stored row as an observed event resolves it.
func Recorded(raw []byte, workspace *string, labels []Label) (Entry, bool) {
	in, ok := fields.Members(raw)
	if !ok {
		return Entry{}, false
	}
	entry, ok := resolved(in, workspace, labels)
	accept(entry)
	return entry, ok
}

// The order and spelling of every field predate the Go records.
func checkAuditBytes[T any](t *testing.T, want string) {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(want), &value); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(value)
	if err != nil || string(data) != want {
		t.Fatalf("%T encoded as %s, want %s (%v)", value, data, want, err)
	}
}

func TestEntryBytes(t *testing.T) {
	checkAuditBytes[Entry](t, `{"id":"x","at":7,"source":"x","kind":"x","target":{"workspace":"x","workspaceIdentity":"x","relativePath":"x","command":"x","handle":"x","start":"x"},"requestId":"x","readDiagnostic":{"stage":"x","reason":"x"},"diagnosticBinding":"x","outcome":"x","code":"x","durationMs":7,"lifecycle":{"id":"x","phase":"x"},"schema":"x","operationRef":{"owner":"x","operationId":"x","buildId":"x","runtimeId":"x","backendGeneration":"x","binding":"x"},"subjectRef":{"owner":"x","operationId":"x","buildId":"x","runtimeId":"x","backendGeneration":"x","binding":"x"},"timing":{"requestedAt":7,"startedAt":7,"endedAt":7},"exit":{"kind":"x","value":7},"executionFacts":{"mode":"x","rootWaited":true,"outputDrained":true,"groupCleanup":"x","descendantCleanup":"x","timedOut":true,"authorityLost":true},"nativeRefusalReason":"x","auditDetails":{"command":{"state":"x","text":"x","reason":"x"},"stdout":{"state":"x","text":"x","reason":"x"},"stderr":{"state":"x","text":"x","reason":"x"}}}`)
	checkAuditBytes[Entry](t, `{"id":"","at":0,"source":"","kind":"","target":{},"outcome":"","code":null,"durationMs":null}`)
}

func TestEventBytes(t *testing.T) {
	checkAuditBytes[Event](t, `{"at":7,"durationMs":7,"source":"x","kind":"x","target":{},"lifecycle":{"id":"x","phase":"x"},"stated":{"outcome":"x","code":"x"}}`)
	checkAuditBytes[Event](t, `{"at":0,"durationMs":0,"source":"","kind":"","target":{},"stated":{"outcome":"","code":null}}`)
}

func TestCountersBytes(t *testing.T) {
	checkAuditBytes[SavedCounters](t, `{"unmappedCodes":7,"rejectedMetadata":7,"recentRejections":[{"kind":"x","issues":[{"path":"x","code":"x"}]}],"writeFailures":7,"droppedEntries":7,"unrecordedUncertainEntries":7}`)
	checkAuditBytes[SavedCounters](t, `{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":null,"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}`)
	checkAuditBytes[SavedCounters](t, `{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":[],"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}`)
	checkAuditBytes[SavedCounters](t, `{"unmappedCodes":0,"rejectedMetadata":0,"recentRejections":[{"kind":"x","issues":[]},{"kind":"y","issues":null}],"writeFailures":0,"droppedEntries":0,"unrecordedUncertainEntries":0}`)
}
