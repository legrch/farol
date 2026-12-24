package connection

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestTheLaunchIsNotSpentWhileClosed(t *testing.T) {
	ctx := context.Background()
	w := &world{closed: true, run: "started"}
	s := serve(t, w)
	if got, err := s.Launch(ctx, LaunchCommand{}); err != nil || got.Status != Refused || got.Run != "" {
		t.Fatal(got, err)
	}
	expect(t, w)
	w.set(func() { w.closed = false })
	if got, err := s.Launch(ctx, LaunchCommand{}); err != nil || got.Status != Done || got.Run != "started" {
		t.Fatal(got, err)
	}
	w.set(func() { w.run = runUnknown })
	if got, err := s.Launch(ctx, LaunchCommand{}); err != nil || got.Status != Unknown || got.Code == "" {
		t.Fatal(got, err)
	}
}

// What the cores before this one started is counted before anything is started.
func TestTheLaunchHandsOverTheRestartsFirst(t *testing.T) {
	w := &world{run: "started"}
	s := serve(t, w)
	command := LaunchCommand{ConnectionLaunch: capability.ConnectionLaunch{Successor: true}, Restarts: connector.Restarts{1}}
	if _, err := s.Launch(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "inherit", "launch", "launched")

	// A start that something busy holds back is still the launch's.
	w = &world{run: runWaiting}
	if _, err := serve(t, w).Launch(context.Background(), command); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "inherit", "launch")
}

// The first check of the folder failed and it is checked again: the start that
// follows is the launch's too, and only then the launch ends.
func TestAStartAfterARetriedCheckIsStillTheLaunchs(t *testing.T) {
	w := &world{run: "check-failed", restoring: true}
	s := serve(t, w)
	if _, err := s.Launch(context.Background(), LaunchCommand{ConnectionLaunch: capability.ConnectionLaunch{Successor: true}}); err != nil {
		t.Fatal(err)
	}
	look := func() {
		t.Helper()
		if _, err := s.Watch(context.Background(), WatchQuery{}); err != nil {
			t.Fatal(err)
		}
	}
	look()
	expect(t, w, "inherit", "launch")
	w.set(func() { w.restoring = false })
	look()
	look()
	expect(t, w, "inherit", "launch", "launched")
}

func TestACalledOffUpdateGivesItsOwnDrainBackOnce(t *testing.T) {
	ctx := context.Background()
	w := &world{state: capability.ConnectionState{Running: true}, stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, run: "started"}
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
	w := &world{stop: capability.ConnectionAnswer{Status: Done}, stopped: Done, state: capability.ConnectionState{Running: true}, run: "started"}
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

func TestACommandOfAnotherOwnerIsAnnouncedAndTheOwnerTakesOver(t *testing.T) {
	ctx := context.Background()
	w := &world{}
	s := serve(t, w)
	for _, answered := range []bool{false, true} {
		if _, err := s.Commanded(ctx, CommandedCommand{Answered: answered}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Supersede(ctx, SupersedeCommand{}); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "changing", "answered", "supersede")
}
