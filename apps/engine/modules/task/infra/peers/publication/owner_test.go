package publication

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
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
	if got, err := way.Owner(ctx, other); got != nil || err != domain.ErrUnavailable || scratch.opens != 0 {
		t.Fatal("another task's way", got, err, scratch.opens)
	}
	late := g
	late.Now = func() time.Time { return time.Unix(2000, 0) }
	if got, err := (Owners{Grants: late}).Owner(ctx, binding); got != nil || err != domain.ErrUnavailable {
		t.Fatal("an expired route is a way", got)
	}
	live := source.current
	for name, change := range map[string]func(*publication.Current){
		"withdrawing": func(c *publication.Current) { c.Withdrawing = true },
		"withdrawn":   func(c *publication.Current) { c.Revision++ },
		"unknown":     func(c *publication.Current) { c.Unknown = true },
		"exhausted":   func(c *publication.Current) { c.Exhausted = true },
	} {
		source.current = live
		change(&source.current)
		scratch.opens = 0
		if got, err := way.Owner(ctx, binding); got != nil || err != domain.ErrUnavailable || scratch.opens != 0 {
			t.Error(name, got, err, scratch.opens)
		}
	}
	source.current = publication.Current{Revision: 4}
	scratch.opens = 0
	if got, err := way.Owner(ctx, binding); got != nil || err != domain.ErrUnavailable || scratch.opens != 0 {
		t.Fatal("a withdrawn route is a way", got, err, scratch.opens)
	}
}

// The folder of a turn may move while its route is current. The live way is given
// as ever, and beside it the one that only stops.
func TestTheWayThatOnlyStopsStandsBesideACurrentRoute(t *testing.T) {
	ctx := context.Background()
	s := approved(t, true)
	if got, err := s.way.Stopping(ctx, s.binding); got != nil || err != domain.ErrUnavailable {
		t.Fatal("a route nobody read", got, err)
	}
	s.seen(t)
	live, err := s.way.Owner(ctx, s.binding)
	if err != nil || codex.SelectedProfile(live.Selection).Selection.StopOnly {
		t.Fatal(live, err)
	}
	stop, err := s.way.Stopping(ctx, s.binding)
	if err != nil || !codex.SelectedProfile(stop.Selection).Selection.StopOnly || stop.Capabilities != (task.Capabilities{Cancel: true}) || stop.Selection.Binding() != s.binding {
		t.Fatal(stop, err)
	}
	// What it is verified by is the selection that says so.
	if err := stop.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal(err)
	}
	other := s.binding
	other.Model = "other"
	if got, err := s.way.Stopping(ctx, other); got != nil || err != domain.ErrUnavailable {
		t.Fatal("another task's way", got, err)
	}
}

// The retained grant of the owner's stop measures the server each time it is
// asked, as a live one does.
func TestAStopIsOfTheServerThatListensNow(t *testing.T) {
	ctx := context.Background()
	socket, replace := listening(t, "/s")
	s := approved(t, true)
	s.carried.Codex.Selection.SocketPath = socket
	s.carried.Codex.Interrupt = codex.InterruptQualification{Selection: s.carried.Codex.Selection, Witness: interrupt(s.carried.Codex.Selection)}
	s.seen(t).withdrawn()
	first := s.only(t, s.binding)
	replace(true)
	next := s.only(t, s.binding)
	if got := codex.SelectedProfile(next.Selection).Selection.Server; got != codex.ServerOf(socket) || next.Selection == first.Selection {
		t.Fatal("not the server that listens", got)
	}
	if err := next.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal(err)
	}
	if err := first.Authority.Recheck(ctx, s.binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("the stop of the former server still writes", err)
	}
}
