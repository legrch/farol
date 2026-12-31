package audit

import (
	"encoding/json"
	"testing"
)

const identifier = "11111111-2222-4333-8444-555555555555"

func valid() map[string]any {
	return map[string]any{"id": identifier, "at": 1, "source": "You", "kind": "general.update", "target": map[string]any{}, "outcome": "done", "code": nil, "durationMs": 1}
}

func execution() map[string]any {
	in := valid()
	maps := map[string]any{"schema": "farol.operation/2", "operationRef": nil, "subjectRef": nil, "timing": nil, "exit": nil, "executionFacts": nil}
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
