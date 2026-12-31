package settings

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// excluding is a change to exactly these exclusions of the one folder.
func excluding(paths ...string) request.Change {
	if paths == nil {
		paths = []string{}
	}
	input, err := json.Marshal(paths)
	if err != nil {
		panic(err)
	}
	return requested("exclude", `{"workspaceId":"`+folderID+`","excludedPaths":`+string(input)+`}`)
}

// Whatever ended a change that takes something away, the next engine is told
// that it is held, unless it is known as saved and published.
func TestWhateverEndsAReductionIsToldToTheNextEngine(t *testing.T) {
	excluded := func(t *testing.T) *document.Object {
		return afterChange(t, verified(t), excluding("/a/b"))
	}
	swap := excluding("/a/secrets")
	for name, row := range map[string]struct {
		before func(*testing.T, *Service, *world)
		change request.Change
		want   Status
	}{
		"a mixed change whose withdrawal failed": {func(_ *testing.T, _ *Service, w *world) { w.withdraw = errPort }, swap, Unknown},
		"a mixed change after a failed withdrawal": {func(t *testing.T, s *Service, w *world) {
			w.withdraw = errPort
			outcome(t, change(t, s, widening()), Unknown, codeWriteFailed)
		}, swap, Refused},
		"a change over a lost writer": {func(_ *testing.T, s *Service, _ *world) { s.lose() }, swap, Refused},
		"a change over a writer lost by a publication": {func(t *testing.T, s *Service, w *world) {
			w.publish = errPort
			outcome(t, change(t, s, widening()), Unknown, codeWriteFailed)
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
	if got := opensComputer(t, s); got.Status != Refused || got.Withheld {
		t.Fatal("a page visit is held", got.Status, got.Withheld)
	}
	// What gives access alone is held for nobody.
	s, w := open(t, excluded(t))
	w.withdraw = errPort
	if got := owned(t, s, excluding()); got.Status != Unknown || got.Withheld {
		t.Fatal(got.Status, got.Withheld)
	}
}

func stop(t *testing.T, s *Service) <-chan struct{} {
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if _, err := s.StopOwnWork(context.Background(), StopOwnWorkCommand{}); err != nil {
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

// StopOwnWork joins the one under way, and nothing is published after it was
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

// A Restore asked for after the stop answers that the approval is still owed
// and reaches no publisher.
func TestARestoreAfterTheStopPublishesNothing(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 1)
	if _, err := s.StopOwnWork(t.Context(), StopOwnWorkCommand{}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Restore(t.Context(), RestoreCommand{})
	if err != nil || !got.Owed || got.Served.Kind != settings.ServedNone || w.publications != 0 || w.order() != "" {
		t.Fatal("published after the stop", got, err, w.publications)
	}
}

// A runtime that retires gives the program up. Once that is answered nothing is
// measured, amended or shown any more, and no later publication starts one.
func TestTheEndOfTheServiceEndsTheCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p := probes(t, overARoute(t))
		// The refusal of a check that was given up is no row either.
		p.refused = &settings.SchemaRefusal{Proof: "base", Code: "LACKING"}
		rows := &refusalRows{}
		s.deps.Refusals = rows
		publishes(t, s)
		synctest.Wait()
		w.order()
		before, begun := sequence(t, s), time.Now()
		if _, err := s.StopOwnWork(t.Context(), StopOwnWorkCommand{}); err != nil || !p.ended.Load() || time.Since(begun) != 0 {
			t.Fatal("the program was not ended at once", err, time.Since(begun))
		}
		close(p.let)
		s.probing.begun = false
		s.startProbe(t.Context())
		synctest.Wait()
		if p.runs.Load() != 1 || provenOf(t, s) != nil || w.order() != "" || sequence(t, s) != before || len(rows.told) != 0 {
			t.Fatal("went on after the end", p.runs.Load(), rows.told)
		}
	})
}

// The result waits for its turn. Given up there, it is dropped: whoever holds the
// turn does not hold the end back.
func TestTheEndOfTheServiceDropsAResultThatWaitsForItsTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p := probes(t, overARoute(t))
		publishes(t, s)
		synctest.Wait()
		w.order()
		s.turn.lock()
		close(p.let)
		synctest.Wait()
		if !p.ended.Load() || provenOf(t, s) != nil {
			t.Fatal("taken outside a turn")
		}
		if _, err := s.StopOwnWork(t.Context(), StopOwnWorkCommand{}); err != nil {
			t.Fatal(err)
		}
		s.turn.unlock()
		synctest.Wait()
		if provenOf(t, s) != nil || w.order() != "" {
			t.Fatal("taken after the end")
		}
	})
}
