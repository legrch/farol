package settings

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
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
			got := owned(t, s, row.change)
			if got.Status != row.want || !got.Withheld {
				t.Fatal(got.Status, got.Code, got.Withheld)
			}
			if shown, err := s.Snapshot(t.Context(), SnapshotQuery{}); err != nil || !shown.Withheld {
				t.Fatal("not shown", err)
			}
		})
	}
	// A record that Farol makes itself over a lost writer is none of his changes.
	s, _ := open(t, excluded(t))
	s.lose()
	if got := change(t, s, ChangeCommand{Edit: opensComputer}); got.Status != Refused || got.Withheld {
		t.Fatal("a page visit is held", got.Status, got.Withheld)
	}
	// What gives access alone is held for nobody.
	s, w := open(t, excluded(t))
	w.withdraw = errPort
	if got := owned(t, s, ChangeCommand{Edit: excluding()}); got.Status != Unknown || got.Withheld {
		t.Fatal(got.Status, got.Withheld)
	}
}

// The record of an edit is no change of the owner: over a writer that serves
// nothing any more it is not held as one.
func TestTheRecordOfAnEditIsNotHeldAsAChangeOfTheOwner(t *testing.T) {
	for name, fail := range map[string]func(*Service, *world){
		"withdrawal":  func(_ *Service, w *world) { w.withdraw = errPort },
		"publication": func(_ *Service, w *world) { w.publish = errPort },
		"lost writer": func(s *Service, _ *world) { s.lose() },
	} {
		s, w := open(t, verified(t))
		expected := slot(t, s)
		fail(s, w)
		got := replace(t, s, ReplaceCommand{Expected: expected, Next: pending(), Invalidate: true})
		shown, err := s.Snapshot(t.Context(), SnapshotQuery{})
		if err != nil || got.Publication == repo.DocumentCommitted || shown.Withheld || w.served {
			t.Error(name, got.Publication, shown.Withheld, w.served, err)
		}
	}
}

// Forgetting the chosen Codex takes something away like any other reduction,
// though no comparison of approvals shows it.
func TestAForgottenCodexThatIsNotSavedStaysHeld(t *testing.T) {
	forget := ChangeCommand{Edit: rules.ClearHost, Host: true}
	for name, fail := range map[string]func(*Service, *world){
		"a failed save": func(_ *Service, w *world) { w.save = errPort },
		"a writer lost during the change": func(s *Service, w *world) {
			w.on = map[string]func(){"withdraw": s.lose}
		},
	} {
		s, w := open(t, chosenCodex(t))
		w.moved = true
		fail(s, w)
		if got := owned(t, s, forget); got.Status == Done || !got.Withheld {
			t.Fatal(name, got.Status, got.Code, got.Withheld)
		}
		w.save, w.asked = nil, nil
		if _, err := s.Publish(t.Context(), PublishCommand{}); err != nil || w.served {
			t.Fatal(name, "served with the Codex that was to be forgotten", err)
		}
	}
	next, w := open(t, chosenCodex(t))
	inherit(t, next, WithholdCommand{Changes: []rules.Change{rules.ClearHost}})
	if got, err := next.Publish(t.Context(), PublishCommand{}); err != nil || got.Status != Refused || !got.Withheld || w.served {
		t.Fatal("served by the next engine", got, err)
	}
	if got := owned(t, next, forget); got.Status != Done || got.Withheld || !w.served {
		t.Fatal("the same change again", got.Status, got.Code, got.Withheld, w.served)
	}
}

func inherit(t *testing.T, s *Service, command WithholdCommand) {
	t.Helper()
	if _, err := s.Withhold(t.Context(), command); err != nil {
		t.Fatal(err)
	}
}

// A change without an answer is compared with the saved document: what was saved
// is held for nobody, and what was not is held until he settles it. Nothing
// is written for it.
func TestAChangeWithoutAnAnswerIsComparedWithTheFile(t *testing.T) {
	remove := rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.Remove(s, folderID) })
	readOnly := rules.Ruled(func(s rules.State) (rules.Delta, error) { return rules.SetAccess(s, folderID, authority.ReadAccess) })
	saved := func(change rules.Change, d *document.Object) *document.Object {
		next, err := change(d)
		if err != nil {
			t.Fatal(err)
		}
		return next
	}
	writable := saved(access("write"), verified(t))
	proven := saved(rules.RecordHost(provenCodex(t), "2026-10-04T09:00:00.000Z"), verified(t))
	for name, row := range map[string]struct {
		file   *document.Object
		change rules.Change
		held   bool
	}{
		"a removal that was saved":        {saved(remove, verified(t)), remove, false},
		"a removal that was not":          {verified(t), remove, true},
		"read only that was saved":        {verified(t), readOnly, false},
		"read only that was not":          {writable, readOnly, true},
		"a change that gives access":      {verified(t), access("write"), false},
		"a Codex that was refused":        {proven, codexAt("/y/codex"), false},
		"a change that cannot be decided": {verified(t), func(*document.Object) (*document.Object, error) { return nil, errPort }, true},
	} {
		s, w := open(t, row.file)
		inherit(t, s, WithholdCommand{Changes: []rules.Change{row.change}})
		got, err := s.Publish(t.Context(), PublishCommand{})
		if err != nil || got.Withheld != row.held || w.served == row.held || !document.Same(w.file, row.file) {
			t.Error(name, got, w.served, err)
		}
		if row.held && w.order() != "withdraw" {
			t.Error(name, "what the last engine published was not withdrawn")
		}
	}
	// The change made again ends it, and so does the owner's word for the file.
	for name, command := range map[string]ChangeCommand{
		"again": {Rule: remove},
		"kept":  {Rule: func(d *document.Object) (*document.Object, error) { return d, nil }, SkipUnchanged: true, Keep: true},
	} {
		s, w := open(t, verified(t))
		inherit(t, s, WithholdCommand{Changes: []rules.Change{remove}})
		if got := owned(t, s, command); got.Status != Done || got.Withheld || !w.served {
			t.Error(name, got.Status, got.Code, got.Withheld, w.served)
		}
	}
	// A file that cannot be read says nothing about the change.
	s, w := open(t, verified(t))
	s.unread, w.loads = true, 1
	inherit(t, s, WithholdCommand{Changes: []rules.Change{remove}})
	if got, err := s.Publish(t.Context(), PublishCommand{}); err != nil || !got.Withheld || w.served {
		t.Error("an unread file", got, err)
	}
}

// A command that is refused before it reaches the settings counts over a lost
// writer alone.
func TestAMissedCommandIsHeldOverALostWriterAlone(t *testing.T) {
	for _, lost := range []bool{false, true} {
		s, _ := open(t, verified(t))
		if lost {
			s.lose()
		}
		if _, err := s.Miss(ByOwner(t.Context()), MissCommand{}); err != nil {
			t.Fatal(err)
		}
		if shown, err := s.Snapshot(t.Context(), SnapshotQuery{}); err != nil || shown.Withheld != lost {
			t.Fatal(lost, shown.Withheld, err)
		}
	}
}
