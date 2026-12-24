package publication

import (
	"context"
	"testing"
	"time"

	publicationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestTheOwnersWayNeedsNoRightButACurrentRouteOfTheTask(t *testing.T) {
	ctx := context.Background()
	source, _ := granting("on-request")
	g, scratch, _ := grants(source)
	g.Retained = new(Retained)
	granted, err := g.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding := granted.Selection.Binding()
	g.See = false
	way := Owners{Grants: g}
	got, err := way.Owner(ctx, binding)
	if err != nil || !got.See || !got.Control || got.Selection.Binding() != binding {
		t.Fatal(got, err)
	}
	other := binding
	other.Model = "other"
	scratch.opens = 0
	if got, err := way.Owner(ctx, other); got != nil || err != task.ErrUnavailable || scratch.opens != 0 {
		t.Fatal("another task's way", got, err, scratch.opens)
	}
	late := g
	late.Now = func() time.Time { return time.Unix(2000, 0) }
	if got, err := (Owners{Grants: late}).Owner(ctx, binding); got != nil || err != task.ErrUnavailable {
		t.Fatal("an expired route is a way", got)
	}
	source.current = publicationct.Current{Revision: 4}
	scratch.opens = 0
	if got, err := way.Owner(ctx, binding); got != nil || err != task.ErrUnavailable || scratch.opens != 0 {
		t.Fatal("a withdrawn route is a way", got, err, scratch.opens)
	}
}
