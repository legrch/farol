package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A completed turn that left no text ended, and its result is not held as the one
// it gave. A turn that ended otherwise gave none.
func TestACompletedResultWithoutATextIsNotRetained(t *testing.T) {
	for end, retained := range map[task.Lifecycle]bool{task.Completed: false, task.Failed: true, task.Interrupted: true} {
		e := start(t)
		id := e.created("op")
		e.codex.end("op", end, "")
		e.status(id)
		out, err := For(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"})
		if err != nil || out.Lifecycle != end || out.Retained != retained || !out.Observed || out.Text != "" {
			t.Fatal(end, out, err)
		}
	}
}
