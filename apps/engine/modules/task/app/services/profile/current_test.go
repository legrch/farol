package profile

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCurrentBuildsAuthorityOnlyForAnAcceptedSelection(t *testing.T) {
	f := newSelectorFixture(t)
	ctx := context.Background()
	in := f.turn()
	built := 0
	command := CurrentCommand{Selection: in.Selection, ChatHandle: "chat", Parent: in.Parent, Authority: func() (client.ProfileAuthority, error) {
		built++
		return f.authority, nil
	}}
	out, err := f.selector.Current(ctx, command)
	if err != nil || built != 1 {
		t.Fatal(out, err)
	}
	if source, ok := f.selector.turns[out.HandleID].turn.Authority.(*Source); !ok || source.parent == nil {
		t.Fatal("current selection lost its parent join")
	}
	broken := errors.New("broken")
	refused := command
	refused.Authority = func() (client.ProfileAuthority, error) { return nil, broken }
	_, err = f.selector.Current(ctx, refused)
	wantClassified(t, err, broken)
	refused = command
	refused.ChatHandle = "missing"
	_, err = f.selector.Current(ctx, refused)
	wantClassified(t, err, task.ErrIdentity)
	f.closed.Store(true)
	if _, err = f.selector.Current(ctx, command); err != task.ErrUnavailable || built != 2 {
		t.Fatal("closed lifetime built an authority", err, built)
	}
}
