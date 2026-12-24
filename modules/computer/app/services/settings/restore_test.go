package settings

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// A command of the owner is refused while the authority is held, so the file and
// the volume are asked before it is taken, and the file again under it.
func TestTheFileAndTheVolumeAreAskedBeforeTheAuthorityIsTaken(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	var asked []string
	var note func(string)
	note = func(point string) {
		w.on[point] = func() {
			asked = append(asked, point)
			note(point)
		}
	}
	w.on = map[string]func(){}
	note("load")
	note("room")
	s.deps.Hold = func(context.Context) (func(), bool) {
		asked = append(asked, "hold")
		return func() { asked = append(asked, "release") }, true
	}
	if got, err := s.Restore(t.Context(), RestoreCommand{}); err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
	if !slices.Equal(asked, []string{"load", "room", "hold", "load", "release"}) {
		t.Fatal(asked)
	}
}

// held is an owed approval whose next reading of the file does not end until it
// is let go.
func held(t *testing.T) (s *Service, w *world, reading, let chan struct{}) {
	t.Helper()
	s, w = open(t, verified(t))
	unreadBack(t, s, w, 1)
	reading, let = make(chan struct{}), make(chan struct{})
	w.on = map[string]func(){"load": func() {
		close(reading)
		<-let
	}}
	return s, w, reading, let
}

func start(t *testing.T, s *Service) {
	t.Helper()
	answer(t)(s.StartRestore(t.Context(), StartRestoreCommand{}))
}

func stop(t *testing.T, s *Service) <-chan struct{} {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if _, err := s.StopRestores(context.Background(), StopRestoresCommand{}); err != nil {
			t.Error(err)
		}
	}()
	return stopped
}

func ends(t *testing.T, what string, over <-chan struct{}) {
	t.Helper()
	select {
	case <-over:
	case <-time.After(5 * time.Second):
		t.Fatal("did not end:", what)
	}
}

// Asking while one is under way starts no second: it would reach the volume.
func TestOneRestoreRunsBesideItsCallers(t *testing.T) {
	s, w, reading, let := held(t)
	start(t, s)
	ends(t, "the reading", reading)
	w.on = map[string]func(){"load": func() { t.Error("a second restore reads") }}
	start(t, s)
	time.Sleep(20 * time.Millisecond)
	w.on = nil
	close(let)
	// Joined, then asked: nothing of it runs any more.
	for deadline := time.Now().Add(5 * time.Second); s.owes(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not published")
		}
	}
	ends(t, "the restore", stop(t, s))
	if w.order() != "withdraw publish" || !w.served {
		t.Fatal("not published once")
	}
}

// StopRestores joins the one under way, and nothing is published after it was
// asked: not by that one and not by a later asking.
func TestNothingIsPublishedOnceTheRestoresAreStopped(t *testing.T) {
	s, w, reading, let := held(t)
	start(t, s)
	ends(t, "the reading", reading)
	stopped := stop(t, s)
	select {
	case <-stopped:
		t.Fatal("stopped beside a restore under way")
	case <-time.After(20 * time.Millisecond):
	}
	close(let)
	ends(t, "the stop", stopped)
	start(t, s)
	if got, err := s.Restore(t.Context(), RestoreCommand{}); err != nil || got.Status != Done {
		t.Fatal(got, err)
	}
	if w.order() != "" || w.served || w.fenced.Load() {
		t.Fatal("published after the stop")
	}
}

// excluding is a change to exactly these exclusions of the one folder.
func excluding(paths ...any) func(*document.Object) (*document.Object, error) {
	return func(d *document.Object) (*document.Object, error) {
		folder, _ := d.List("computer.workspaces")[0].(*document.Object)
		return d.With("revision", d.Count("revision")+1).
			With("computer.workspaces", []any{folder.With("excludedPaths", append([]any{}, paths...))}), nil
	}
}

// Whatever ended a change that takes something away, the next engine is told
// that it is held, unless it is known as saved and published.
func TestWhateverEndsAReductionIsToldToTheNextEngine(t *testing.T) {
	excluded := func(t *testing.T) *document.Object {
		saved, err := excluding("/a/b")(verified(t))
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	swap := ChangeCommand{Edit: excluding("/a/secrets")}
	for name, row := range map[string]struct {
		before func(*testing.T, *Service, *world)
		change ChangeCommand
		want   Status
	}{
		"a mixed change whose withdrawal failed": {func(_ *testing.T, _ *Service, w *world) { w.withdraw = errPort }, swap, Unknown},
		"a mixed change after a failed withdrawal": {func(t *testing.T, s *Service, w *world) {
			w.withdraw = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: access("write")}), Unknown, codeWriteFailed)
		}, swap, Refused},
		"a change over a lost writer": {func(_ *testing.T, s *Service, _ *world) { s.lose() }, swap, Refused},
		"a change over a writer lost by a publication": {func(t *testing.T, s *Service, w *world) {
			w.publish = errPort
			outcome(t, change(t, s, ChangeCommand{Edit: access("write")}), Unknown, codeWriteFailed)
		}, swap, Refused},
		"a writer lost during the change": {func(_ *testing.T, s *Service, w *world) {
			w.on = map[string]func(){"withdraw": s.lose}
		}, swap, Refused},
		"a save that failed": {func(_ *testing.T, _ *Service, w *world) { w.save = errPort }, swap, Refused},
		"a save of unknown outcome whose file is not read": {func(_ *testing.T, _ *Service, w *world) {
			w.submit, w.loads = errPort, 1
		}, swap, Unknown},
	} {
		t.Run(name, func(t *testing.T) {
			s, w := open(t, excluded(t))
			w.served = true
			row.before(t, s, w)
			got := change(t, s, row.change)
			if got.Status != row.want || !got.Withheld {
				t.Fatal(got.Status, got.Code, got.Withheld)
			}
			if shown, err := s.Snapshot(t.Context(), SnapshotQuery{}); err != nil || !shown.Withheld {
				t.Fatal("not shown", err)
			}
		})
	}
	// What gives access alone is held for nobody.
	s, w := open(t, excluded(t))
	w.withdraw = errPort
	if got := change(t, s, ChangeCommand{Edit: excluding()}); got.Status != Unknown || got.Withheld {
		t.Fatal(got.Status, got.Withheld)
	}
}

// A guarded edit withdraws the check of the folder with its record.
func TestWhateverEndsAGuardedReductionIsToldToTheNextEngine(t *testing.T) {
	for name, fail := range map[string]func(*Service, *world){
		"withdrawal":  func(_ *Service, w *world) { w.withdraw = errPort },
		"save":        func(_ *Service, w *world) { w.save = errPort },
		"publication": func(_ *Service, w *world) { w.publish = errPort },
		"lost writer": func(s *Service, _ *world) { s.lose() },
	} {
		s, w := open(t, verified(t))
		expected := slot(t, s)
		fail(s, w)
		got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true})
		shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
		if err != nil || got.Publication == repo.DocumentCommitted || !shown.Withheld {
			t.Error(name, got.Publication, shown.Withheld, err)
		}
	}
}
