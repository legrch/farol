package task

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A cancel carries no message and every other change a bounded one.
func TestOnlyACancelCarriesNoMessage(t *testing.T) {
	for _, c := range []struct {
		message string
		action  task.Action
		valid   bool
	}{
		{"", task.Cancel, true}, {"next", task.Cancel, false}, {"next", task.Message, true}, {"", task.Message, false},
		{strings.Repeat("a", 32769), task.Create, false},
	} {
		if validRequest(mutationCommand{"op", "task-1", c.message, c.action}) != c.valid {
			t.Fatal(c.action, len(c.message))
		}
	}
}

func TestAnExactTargetIsNeitherSuppliedNorChangedOnReplay(t *testing.T) {
	at := reference(task.Codex, "turn-1")
	published := task.Intent{ExactDispatchID: "create-1", Expected: at}
	if !exactTargetMatches(published, "create-1", &at) || exactTargetMatches(published, "", nil) || !exactTargetMatches(task.Intent{}, "create-1", nil) {
		t.Fatal("exact target of a replay")
	}
	other := reference(task.Codex, "turn-2")
	if exactTargetMatches(published, "create-1", &other) || exactTargetMatches(published, "other", &at) {
		t.Fatal("changed exact target accepted")
	}
}
