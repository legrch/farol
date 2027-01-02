package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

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
	if err != nil || selectionclient.SelectedProfile(live.Selection).Selection.StopOnly {
		t.Fatal(live, err)
	}
	stop, err := s.way.Stopping(ctx, s.binding)
	if err != nil || !selectionclient.SelectedProfile(stop.Selection).Selection.StopOnly || stop.Capabilities != (task.Capabilities{Cancel: true}) || stop.Selection.Binding() != s.binding {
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
	s.carried.Codex.Interrupt = selectionclient.InterruptQualification{
		Selection: s.carried.Codex.Selection,
		Witness:   interrupt(s.carried.Codex.Selection),
	}
	s.seen(t).withdrawn()
	first := s.only(t, s.binding)
	replace(true)
	next := s.only(t, s.binding)
	if got := selectionclient.SelectedProfile(next.Selection).Selection.Server; got != boundaryclient.ServerOf(socket) || next.Selection == first.Selection {
		t.Fatal("not the server that listens", got)
	}
	if err := next.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal(err)
	}
	if err := first.Authority.Recheck(ctx, s.binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("the stop of the former server still writes", err)
	}
}
