package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTasksCompareTheFactsOfBothDocuments(t *testing.T) {
	var before, after []byte
	tasks := Tasks{Compare: func(_ context.Context, a, b []byte) (bool, error) {
		before, after = a, b
		return true, nil
	}}
	first := kept(t, "")
	changed, err := tasks.Changed(t.Context(), first, first.With("computer.generation", 2.0))
	if err != nil || !changed || !strings.Contains(string(before), `"generation":"1"`) || !strings.Contains(string(after), `"generation":"2"`) {
		t.Fatalf("%v %v\n%s\n%s", changed, err, before, after)
	}
}

func TestModelsAskForACodexTask(t *testing.T) {
	var config, selection []byte
	answer, failure := true, error(nil)
	models := Models{Resolve: func(_ context.Context, c, s []byte) (bool, error) {
		config, selection = c, s
		return answer, failure
	}}
	if !models.Ready(t.Context(), 1, nil) || string(config) != "null" || string(selection) != `{"harness":"codex"}` {
		t.Fatalf("%s %s", config, selection)
	}
	answer, failure = true, errors.New("unavailable")
	if models.Ready(t.Context(), 1, nil) {
		t.Fatal("ready without an answer")
	}
}
