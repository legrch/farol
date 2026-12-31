package handoff

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// How often the caller is asked is how many places may still keep a change back
// or withhold an answer.
func TestEachOperationAsksItsCallerAsOftenAsBefore(t *testing.T) {
	e := start(t)
	asked := 0
	call := forCaller(e.Service, func(context.Context) error { asked++; return nil })
	ctx, id := context.Background(), e.taskID("op")
	for _, step := range []struct {
		name string
		want int
		ask  func() error
	}{
		{"create", 9, func() error { _, err := call.Create(ctx, creating("op")); return err }},
		{"status", 4, func() error { _, err := call.Status(ctx, StatusQuery{TaskID: id}); return err }},
		{"message", 8, func() error { _, err := call.Message(ctx, following(id, "op", "steer")); return err }},
		{"continue", 8, func() error {
			e.codex.end("op", task.Completed, "")
			_, err := call.Continue(ctx, ContinueCommand(following(id, "op", "next")))
			return err
		}},
		{"stop", 10, func() error { _, err := call.Stop(ctx, stopping(id, "next", "stop")); return err }},
	} {
		asked = 0
		if err := step.ask(); err != nil || asked != step.want {
			t.Fatal(step.name, asked, err)
		}
	}
}

func TestACallWithoutACallerReadsNothing(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.reads = 0
	call, ctx, stored := forCaller(e.Service, nil), context.Background(), e.bytes()
	failed := func(_ any, err error) error { return err }
	for name, err := range map[string]error{
		"catalogue": failed(call.Catalogue(ctx, CatalogueQuery{})),
		"list":      failed(call.List(ctx, ListQuery{})),
		"status":    failed(call.Status(ctx, StatusQuery{TaskID: id})),
		"result":    failed(call.Result(ctx, ResultQuery{TaskID: id, DispatchID: "op"})),
		"operation": failed(call.Operation(ctx, OperationQuery{OperationID: "op"})),
		"create":    failed(call.Create(ctx, creating("next"))),
		"message":   failed(call.Message(ctx, following(id, "op", "steer"))),
		"continue":  failed(call.Continue(ctx, ContinueCommand(following(id, "op", "next")))),
		"stop":      failed(call.Stop(ctx, stopping(id, "op", "stop"))),
	} {
		if err != task.ErrUnavailable {
			t.Error(name, err)
		}
	}
	if e.reads != 0 || e.codex.sent() != 1 || !bytes.Equal(stored, e.bytes()) {
		t.Fatal("something was read, stored or sent", e.reads)
	}
}
