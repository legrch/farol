package handoff

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/capability"
	"github.com/legrch/farol/modules/task/domain/task"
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
		page, err := e.List(context.Background(), ListQuery{Caller: allowed, Limit: 2, Cursor: cursor})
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
		if _, err := e.List(context.Background(), ListQuery{Caller: allowed, Limit: limit}); !errors.Is(err, task.ErrInvalid) {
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
		"root":   binding(func(b *task.Binding) { b.Project.Inode, b.Writer.Inode = "9", "9" }),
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
				_, status := e.Status(context.Background(), StatusQuery{Caller: allowed, TaskID: asked})
				_, result := e.Result(context.Background(), ResultQuery{Caller: allowed, TaskID: asked, DispatchID: "op"})
				for _, err := range []error{status, result} {
					if err != task.ErrNotFound {
						t.Fatal(asked, "told apart", err)
					}
				}
			}
			for _, asked := range []string{"op", "never"} {
				if _, err := e.Operation(context.Background(), OperationQuery{Caller: allowed, OperationID: asked}); err != task.ErrNotFound {
					t.Fatal(asked, err)
				}
			}
			if _, err := e.Create(context.Background(), creating("op")); err == nil || e.codex.sent() != 1 {
				t.Fatal("the same operation ran twice", err)
			}
		})
	}
	// A journal belongs to one profile, so another one's grant opens nothing here.
	e := start(t)
	e.created("op")
	e.grant.Origin.ProfileID = "other"
	if _, err := e.List(context.Background(), ListQuery{Caller: allowed}); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}
