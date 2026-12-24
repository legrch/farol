package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSourceJoinsItsSelectionToTheCurrentParent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	original := &Source{selection: f.authority, profile: f.service, original: f.turn().Parent}
	if err := original.RecheckParent(ctx, original.original); err != task.ErrUnavailable {
		t.Fatal("unselected parent was current", err)
	}
	first, err := original.selectParent(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	next, err := first.selectParent(ctx, "chat")
	if err != nil {
		t.Fatal(err)
	}
	grant, parent := first.Joined()
	nextGrant, nextParent := next.Joined()
	if first == next || grant != nextGrant || parent == nextParent || original.parent != nil {
		t.Fatal("follow-up replaced the grant or reused the parent")
	}
	f.calls = nil
	f.authority.resolvedValue = fixtureBinding()
	if b, err := next.Resolve(ctx, task.Selection{}); err != nil || b != fixtureBinding() || next.Recheck(ctx, b) != nil || next.RecheckParent(ctx, original.original) != nil {
		t.Fatal(b, err)
	}
	if len(f.calls) != 3 || f.calls[2] != "parent" {
		t.Fatal(f.calls)
	}
	f.onParent = func() { f.closed.Store(true) }
	if err := next.RecheckParent(ctx, original.original); err != task.ErrUnavailable {
		t.Fatal("late close ignored", err)
	}
}

func TestSourceRefusesUnavailableForeignAndBrokenParents(t *testing.T) {
	broken := errors.New("broken")
	ctx := context.Background()
	var absent *Source
	for name, source := range map[string]*Source{"nil": absent, "selection": {}, "profile": {selection: &fixtureAuthority{}}} {
		if next, err := source.selectParent(ctx, "chat"); next != nil || err != task.ErrUnavailable {
			t.Fatal(name, next, err)
		}
	}
	for name, c := range map[string]struct {
		change func(*fixture, *peer.ProfileChat)
		handle string
		want   error
	}{
		"closed":  {func(f *fixture, _ *peer.ProfileChat) { f.closed.Store(true) }, "chat", task.ErrUnavailable},
		"missing": {func(*fixture, *peer.ProfileChat) {}, "missing", task.ErrIdentity},
		"foreign": {func(_ *fixture, c *peer.ProfileChat) { c.Binding.TaskID = "other" }, "chat", task.ErrIdentity},
		"admission": {func(_ *fixture, c *peer.ProfileChat) {
			c.Admission = func() (func(task.Parent) (peer.ProfileParent, error), error) { return nil, broken }
		}, "chat", task.ErrUnavailable},
		"peer": {func(_ *fixture, c *peer.ProfileChat) {
			c.Admission = func() (func(task.Parent) (peer.ProfileParent, error), error) {
				return func(task.Parent) (peer.ProfileParent, error) { return nil, broken }, nil
			}
		}, "chat", broken},
		"current": {func(f *fixture, _ *peer.ProfileChat) { f.parentErr = broken }, "chat", broken},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			first, err := (&Source{selection: f.authority, profile: f.service, original: f.turn().Parent}).selectParent(ctx, "chat")
			if err != nil {
				t.Fatal(err)
			}
			chat := f.chats["chat"]
			c.change(f, &chat)
			f.chats["chat"] = chat
			if next, err := first.selectParent(ctx, c.handle); next != nil || err != c.want {
				t.Fatal(next, err)
			}
		})
	}
}

func TestSameChatTaskAcceptsOnlyTheExactTurnOrALaterOne(t *testing.T) {
	old := fixtureChat(&fixture{}).Binding
	old.TurnGeneration = 2
	later := old
	later.TurnGeneration, later.TurnID, later.OperationID = 3, "next", "next-operation"
	if !sameChatTask(old, old) || !sameChatTask(old, later) {
		t.Fatal("original Chat task refused")
	}
	for name, change := range map[string]func(*peer.ProfileChatBinding){
		"profile":     func(b *peer.ProfileChatBinding) { b.ProfileID = "other" },
		"generation":  func(b *peer.ProfileChatBinding) { b.BackendGeneration = "other" },
		"owner":       func(b *peer.ProfileChatBinding) { b.OwnerID = "other" },
		"session":     func(b *peer.ProfileChatBinding) { b.SessionID = "other" },
		"task":        func(b *peer.ProfileChatBinding) { b.TaskID = "other" },
		"epoch":       func(b *peer.ProfileChatBinding) { b.TaskEpoch++ },
		"participant": func(b *peer.ProfileChatBinding) { b.ParticipantID = "other" },
		"older":       func(b *peer.ProfileChatBinding) { b.TurnGeneration = 1 },
	} {
		next := later
		change(&next)
		if sameChatTask(old, next) {
			t.Fatal(name, "another Chat task accepted")
		}
	}
	changed := old
	changed.TurnID = "other"
	if sameChatTask(old, changed) {
		t.Fatal("same generation with another turn accepted")
	}
}
