package relay

import (
	"context"
	"errors"
	"testing"

	chatct "github.com/legrch/farol/apps/engine/modules/chat/contracts/admission"
)

type owned struct {
	binding *chatct.TaskBinding
	err     error
}

func (o owned) WithCurrent(_ context.Context, inspect func(*chatct.TaskBinding) error) error {
	if o.err != nil {
		return o.err
	}
	return inspect(o.binding)
}

func TestCheckAcceptsOnlyTheCurrentTurn(t *testing.T) {
	expected := portBinding(published())
	exact := chatct.TaskBinding{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn"}
	check := func(o owned) error {
		return (&current{owner: o, unavailable: unavailable}).Check(context.Background(), expected)
	}
	if err := check(owned{binding: &exact}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*chatct.TaskBinding){
		func(b *chatct.TaskBinding) { b.OwnerID = "x" }, func(b *chatct.TaskBinding) { b.SessionID = "x" },
		func(b *chatct.TaskBinding) { b.TaskID = "x" }, func(b *chatct.TaskBinding) { b.TaskEpoch++ },
		func(b *chatct.TaskBinding) { b.ParticipantID = "x" }, func(b *chatct.TaskBinding) { b.TurnID = "x" },
	} {
		changed := exact
		change(&changed)
		if err := check(owned{binding: &changed}); err == nil || err.Error() != "unavailable" {
			t.Fatal(changed, err)
		}
	}
	if err := check(owned{}); err == nil || err.Error() != "unavailable" {
		t.Fatal("absent turn", err)
	}
	failure := errors.New("owner")
	if err := check(owned{err: failure}); err != failure {
		t.Fatal(err)
	}
}

func TestNewAdmissionNeedsTheCapturedOwner(t *testing.T) {
	if NewAdmission(nil, unavailable) != nil {
		t.Fatal("absent owner")
	}
	owner := NewAdmission(&chatct.Current{}, unavailable)
	var failure *chatct.Failure
	if err := owner.Check(context.Background(), portBinding(published())); !errors.As(err, &failure) {
		t.Fatal(err)
	}
	if guard, err := owner.Guard(); guard == nil || err != nil {
		t.Fatal(err)
	}
	if guard, err := (&current{}).Guard(); guard != nil || err == nil {
		t.Fatal("guard without an owner")
	}
}
