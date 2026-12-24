package codex

import (
	"testing"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestTurnLifecycleMapsOnlyKnownStatuses(t *testing.T) {
	for raw, want := range map[string]task.Lifecycle{
		`{"status":"inProgress"}`:  task.Running,
		`{"status":"completed"}`:   task.Completed,
		`{"status":"failed"}`:      task.Failed,
		`{"status":"interrupted"}`: task.Interrupted,
	} {
		m, err := parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := turnLifecycle(m); !ok || got != want {
			t.Fatalf("%s: %v %v", raw, got, ok)
		}
	}
	for _, raw := range []string{`{}`, `{"status":null}`, `{"status":"paused"}`, `{"status":3}`} {
		m, err := parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := turnLifecycle(m); ok || got != task.Unknown {
			t.Fatalf("%s accepted: %v", raw, got)
		}
	}
}
