package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestACalledOffUpdateGivesItsOwnDrainBackOnce(t *testing.T) {
	ctx := context.Background()
	w := &world{state: connector.Process{Running: true}, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, run: "started"}
	s := serve(t, w)
	first, err := s.Stop(ctx, StopCommand{By: Update})
	if err != nil || first.Drain == "" {
		t.Fatal(first, err)
	}
	second, err := s.Stop(ctx, StopCommand{By: Update})
	if err != nil || second.Drain == first.Drain {
		t.Fatal(second, err)
	}
	for _, row := range []struct{ drain, run string }{{"", "skipped"}, {first.Drain, "skipped"}, {second.Drain, "started"}, {second.Drain, "skipped"}} {
		if got, err := s.CalledOff(ctx, CalledOffCommand{Drain: row.drain}); err != nil || got.Status != Done || got.Run != row.run {
			t.Fatal(row, got, err)
		}
	}
}

// The desktop says that it is open again before it asks. Where that has not
// arrived the drain is kept for the next ask.
func TestADrainIsNotSpentOverAClosedDesktop(t *testing.T) {
	ctx := context.Background()
	w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, state: connector.Process{Running: true}, run: "started"}
	s := serve(t, w)
	stopped, err := s.Stop(ctx, StopCommand{By: Update})
	if err != nil || stopped.Drain == "" {
		t.Fatal(stopped, err)
	}
	w.set(func() { w.closed = true })
	for range 2 {
		if got, err := s.CalledOff(ctx, CalledOffCommand{Drain: stopped.Drain}); err != nil || got.Status != Refused || got.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || got.Run != "" {
			t.Fatal(got, err)
		}
	}
	w.set(func() { w.closed = false })
	for _, run := range []string{"started", "skipped"} {
		if got, err := s.CalledOff(ctx, CalledOffCommand{Drain: stopped.Drain}); err != nil || got.Status != Done || got.Run != run {
			t.Fatal(run, got, err)
		}
	}
}
