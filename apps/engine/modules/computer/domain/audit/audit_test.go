package audit

import (
	"encoding/json"
	"testing"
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
	in, ok := members(raw)
	if !ok {
		return Entry{}, false
	}
	entry, ok := resolved(in, workspace, labels)
	accept(entry)
	return entry, ok
}
