package profile

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestBeginCreatesIndependentScopeAfterTheSelectedGrant(t *testing.T) {
	f := newSelectorFixture(t)
	f.calls = nil
	out, err := f.selector.Begin(context.Background(), f.beginCommand())
	if err != nil || out.HandleID != "handle-1" || f.calls[0] != "recheck" {
		t.Fatal(out, err, f.calls)
	}
	want := task.CurrentBinding{OwnerID: "owner", SessionID: "id-1", TaskID: "id-2", TaskEpoch: 1, ParticipantID: "id-3", TurnID: "id-4"}
	got := f.selector.turns["handle-1"]
	if got.turn.Scope != want || got.route != repo.SelectedJournal(f.routes[0]) {
		t.Fatal(got.turn.Scope)
	}
}

func TestBeginRefusals(t *testing.T) {
	broken := errors.New("broken")
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	for name, c := range map[string]struct {
		change func(*selectorFixture, *BeginCommand)
		code   string
		raw    error
	}{
		"authority": {func(_ *selectorFixture, c *BeginCommand) { c.Authority = nil }, "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", nil},
		"grant":     {func(f *selectorFixture, _ *BeginCommand) { f.authority.recheck = broken }, "classified", nil},
		"identity":  {func(f *selectorFixture, _ *BeginCommand) { f.idErr = broken }, "TASK_RUNTIME_UNAVAILABLE", nil},
		"chat":      {func(_ *selectorFixture, c *BeginCommand) { c.ChatHandle = "missing" }, "classified", nil},
		"surface":   {func(f *selectorFixture, _ *BeginCommand) { f.refused = broken }, "", broken},
		"closed":    {func(f *selectorFixture, _ *BeginCommand) { f.closed.Store(true) }, "", task.ErrUnavailable},
		"unselected": {func(f *selectorFixture, _ *BeginCommand) {
			f.retain = func(capability.ProfileTurn) *capability.ProfileTurn { return nil }
		}, "TASK_RUNTIME_OWNER_UNAVAILABLE", nil},
		"sibling": {func(f *selectorFixture, _ *BeginCommand) {
			f.retain = func(turn capability.ProfileTurn) *capability.ProfileTurn {
				turn.Scope.TurnID = "sibling"
				return &turn
			}
		}, "TASK_RUNTIME_OWNER_UNAVAILABLE", nil},
		"late": {func(f *selectorFixture, _ *BeginCommand) { f.onPublish = func() { f.closed.Store(true) } }, "TASK_RUNTIME_OWNER_UNAVAILABLE", nil},
		"full": {func(f *selectorFixture, _ *BeginCommand) {
			for n := range maxSelections {
				f.selector.turns[strconv.Itoa(n)] = nil
			}
		}, "TASK_RUNTIME_UNAVAILABLE", nil},
		"address": {func(f *selectorFixture, _ *BeginCommand) { f.selector.turns["handle-1"] = &selection{} }, "TASK_RUNTIME_UNAVAILABLE", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSelectorFixture(t)
			command := f.beginCommand()
			c.change(f, &command)
			before := len(f.selector.turns)
			out, err := f.selector.Begin(ctx, command)
			if out != nil || len(f.selector.turns) != before {
				t.Fatal("refused selection published", out)
			}
			if c.raw != nil {
				if err != c.raw {
					t.Fatal(err)
				}
				return
			}
			wantCode(t, err, c.code)
		})
	}
	f := newSelectorFixture(t)
	absent := f.turn()
	out, err := f.selector.Begin(context.Background(), BeginCommand{Selection: (*fixtureSelection)(nil), Authority: absent.Authority, ChatHandle: "chat", Parent: absent.Parent})
	wantCode(t, err, "TASK_RUNTIME_INPUT_INVALID")
	if out != nil || len(f.selector.turns) != 0 {
		t.Fatal("absent selection published", out)
	}
	wantCode(t, f.selector.Ready(nil), "TASK_RUNTIME_INPUT_INVALID")
	if err := f.selector.Ready(cancelled); err != task.ErrUnavailable {
		t.Fatal(err)
	}
}
