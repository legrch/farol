package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestListPagesInOrder(t *testing.T) {
	e := start(t)
	for n := range 3 {
		operation := fmt.Sprintf("op-%d", n)
		e.created(operation)
		e.codex.end(operation, task.Completed, "")
	}
	var seen []Row
	cursor := ""
	for {
		page, err := For(e.Service, allowed).List(context.Background(), ListQuery{Limit: 2, Cursor: cursor})
		if err != nil || len(page.Rows) > 2 {
			t.Fatal(page, err)
		}
		seen, cursor = append(seen, page.Rows...), page.Next
		if cursor == "" {
			break
		}
	}
	if len(seen) != 3 || seen[0].TaskID >= seen[1].TaskID || seen[1].TaskID >= seen[2].TaskID {
		t.Fatal(seen)
	}
	for _, limit := range []int{-1, 51} {
		if _, err := For(e.Service, allowed).List(context.Background(), ListQuery{Limit: limit}); !errors.Is(err, task.ErrInvalid) {
			t.Fatal(limit, err)
		}
	}
}

// One part of the grant is swapped at a time. What the swapped caller gets must
// be what it would get had the task never existed.
func TestAnotherGrantSeesNothingOfATask(t *testing.T) {
	binding := func(change func(*task.Binding)) func(*capability.HandoffGrant) {
		return func(g *capability.HandoffGrant) {
			chosen := g.Selection.(selection)
			change(&chosen.binding)
			g.Selection = chosen
		}
	}
	for name, swap := range map[string]func(*capability.HandoffGrant){
		"owner":  func(g *capability.HandoffGrant) { g.Origin.OwnerID = "other" },
		"policy": binding(func(b *task.Binding) { b.ConfigDigest = strings.Repeat("b", 64) }),
		"model":  binding(func(b *task.Binding) { b.Model = "other" }),
		"root":   binding(func(b *task.Binding) { b.Project.Path, b.Writer.Path = "/fixture/other", "/fixture/other" }),
	} {
		t.Run(name, func(t *testing.T) {
			e := start(t)
			id := e.created("op")
			e.stop()
			swapped := e.grant
			swap(&swapped)
			e = e.run(swapped)
			if rows := e.rows(); len(rows) != 0 {
				t.Fatal("rows", rows)
			}
			for _, asked := range []string{id, "t-000000000000000000000000"} {
				_, status := For(e.Service, allowed).Status(context.Background(), StatusQuery{TaskID: asked})
				_, result := For(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: asked, DispatchID: "op"})
				_, message := For(e.Service, allowed).Message(context.Background(), following(asked, "op", "steer"))
				_, next := For(e.Service, allowed).Continue(context.Background(), ContinueCommand(following(asked, "op", "next")))
				_, stop := For(e.Service, allowed).Stop(context.Background(), stopping(asked, "op", "stop"))
				for _, err := range []error{status, result, message, next, stop} {
					if err != task.ErrNotFound {
						t.Fatal(asked, "told apart", err)
					}
				}
			}
			for _, asked := range []string{"op", "never"} {
				if _, err := For(e.Service, allowed).Operation(context.Background(), OperationQuery{OperationID: asked}); err != task.ErrNotFound {
					t.Fatal(asked, err)
				}
			}
			if _, err := For(e.Service, allowed).Create(context.Background(), creating("op")); err == nil || e.codex.sent() != 1 {
				t.Fatal("the same operation ran twice", err)
			}
		})
	}
	// A journal belongs to one profile, so another one's grant opens nothing here.
	e := start(t)
	e.created("op")
	e.grant.Origin.ProfileID = "other"
	if _, err := For(e.Service, allowed).List(context.Background(), ListQuery{}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}

// renumbered is the same grant after a reboot gave the volume another number.
func renumbered(g capability.HandoffGrant) capability.HandoffGrant {
	chosen := g.Selection.(selection)
	chosen.binding.Project.Device, chosen.binding.Writer.Device = "9", "9"
	g.Selection = chosen
	return g
}

// A folder is bound by its path. The tasks in it are the owner's as before; only
// a change needs the binding they were started with.
func TestARenumberedVolumeKeepsItsTasks(t *testing.T) {
	e := start(t)
	id := e.created("op")
	e.stop()
	e = e.run(renumbered(e.grant))
	if rows := e.rows(); len(rows) != 1 || rows[0].TaskID != id {
		t.Fatal("the reboot hid the task", rows)
	}
	if again := e.created("op"); again != id || e.codex.sent() != 1 {
		t.Fatal("a repeat did not answer")
	}
	if _, err := For(e.Service, allowed).Create(context.Background(), creating("second")); err != task.ErrBusy || e.codex.sent() != 1 {
		t.Fatal("the reboot freed the folder of a running task", err)
	}
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Running || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
	if _, err := For(e.Service, allowed).Stop(context.Background(), stopping(id, "op", "stop")); err != task.ErrState || e.codex.sent() != 1 {
		t.Fatal("changed under another binding than it was started with", err)
	}
	e.codex.end("op", task.Completed, "done")
	if s := e.status(id); !s.Observed || s.Row.Lifecycle != task.Completed || s.Capabilities != (task.Capabilities{}) {
		t.Fatal(s)
	}
	if out, err := For(e.Service, allowed).Result(context.Background(), ResultQuery{TaskID: id, DispatchID: "op"}); err != nil || out.Text != "done" {
		t.Fatal(out, err)
	}
	e.created("second")
}

func TestReadOnlyListChecksEveryPageAndNeverDispatches(t *testing.T) {
	e := start(t)
	for i := range 3 {
		op := fmt.Sprintf("page-%d", i)
		id := e.created(op)
		e.codex.end(op, task.Completed, "answer")
		e.status(id)
	}
	e.grant.Control = false
	e = e.restart()
	ctx := context.Background()
	call := For(e.Service, allowed)
	var ids []string
	var cursor string
	for {
		out, err := call.List(ctx, ListQuery{Cursor: cursor, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range out.Rows {
			ids = append(ids, row.TaskID)
		}
		cursor = out.Next
		if cursor == "" {
			break
		}
	}
	if len(ids) != 3 || ids[0] >= ids[1] || ids[1] >= ids[2] || e.codex.sent() != 3 || len(e.clients) != 0 {
		t.Fatal(ids)
	}
}
