package settings

import (
	"strings"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var chosenDigest, otherDigest = strings.Repeat("a", 64), strings.Repeat("d", 64)

// measuredOf is what a check of the Codex with that digest says of the controls.
func measuredOf(digest string, message bool) *settings.Controls {
	controls := &settings.Controls{ExecutableSHA256: digest}
	if message {
		controls.Message = &settings.Control{Kind: "codex-message-schema/v1", Protocol: "codex-app-server/v2",
			BaseSchemaSHA256: strings.Repeat("e", 64), SchemaSHA256: otherDigest}
	}
	return controls
}

// overARoute is a saved document with a task route over the checked Codex at /x/codex.
func overARoute(t *testing.T) *document.Object {
	t.Helper()
	return chosenCodex(t).With("nativeHosts.taskRoute", route(t, "1"))
}

func enable(t *testing.T, s *Service) {
	t.Helper()
	if _, err := s.Enable(t.Context(), EnableCommand{On: true}); err != nil {
		t.Fatal(err)
	}
}

// recordHost saves the Codex at /x/codex with what its check says of the controls.
func recordHost(t *testing.T, s *Service, controls *settings.Controls) Outcome {
	t.Helper()
	host := settings.Host{ExecutablePath: "/x/codex", ExecutableSHA256: controls.ExecutableSHA256, Version: "1.2.3", Protocol: "codex-app-server/v2",
		SchemaSHA256: strings.Repeat("b", 64), BuildID: strings.Repeat("c", 64)}
	return change(t, s, ChangeCommand{Rule: settings.RecordHost(host, "2030-01-01T00:00:00.000Z"), Saved: host.Replaces, Host: true, Beside: s.beside(controls)})
}

func provenOf(t *testing.T, s *Service) *settings.Controls {
	t.Helper()
	result, err := s.Held(t.Context(), HeldQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return result.Controls
}

// What a recorded host says of the further controls travels with the publications of
// a launch that may control tasks, and of no other.
func TestMeasuredControlsTravelBesideTheSavedFacts(t *testing.T) {
	off, w := open(t, verified(t))
	if provenOf(t, off) != nil {
		t.Fatal("something was invented")
	}
	outcome(t, recordHost(t, off, measuredOf(chosenDigest, true)), Done, "")
	if _, err := off.Publish(t.Context(), PublishCommand{}); err != nil || w.carried != nil || off.behind() {
		t.Fatal("a launch without control published a proof", w.carried, err)
	}
	if got := provenOf(t, off); got == nil || got.ExecutableSHA256 != chosenDigest || got.Message == nil {
		t.Fatalf("held %+v", got)
	}

	s, w := open(t, verified(t))
	enable(t, s)
	if s.behind() {
		t.Fatal("something was invented")
	}
	outcome(t, recordHost(t, s, measuredOf(chosenDigest, true)), Done, "")
	if got := w.carried; got == nil || got.ExecutableSHA256 != chosenDigest || got.Message == nil || got.Message.SchemaSHA256 != otherDigest || got.Interrupt != nil || s.behind() {
		t.Fatalf("published %+v", got)
	}
	// The same measurement again owes nothing.
	first := w.carried
	if s.beside(measuredOf(chosenDigest, true))(); s.behind() || !provenOf(t, s).Same(first) {
		t.Fatal("moved")
	}
	// A check that proves nothing withdraws what an earlier one proved, and still
	// says that this Codex was asked.
	outcome(t, recordHost(t, s, measuredOf(chosenDigest, false)), Done, "")
	if got := w.carried; got == nil || got.ExecutableSHA256 != chosenDigest || got.Message != nil || s.behind() {
		t.Fatalf("a withdrawn proof stayed published %+v", got)
	}
}

// A change that waits for its turn has stated nothing yet: the one that holds the
// turn publishes with its own measurement.
func TestAMeasurementIsTakenInItsChangesTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := open(t, verified(t))
		enable(t, s)
		over := make(chan struct{})
		w.on = map[string]func(){"saved": func() {
			go func() {
				defer close(over)
				outcome(t, recordHost(t, s, measuredOf(otherDigest, true)), Done, "")
			}()
			synctest.Wait()
			if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != chosenDigest {
				t.Errorf("held in the turn of the first: %+v", got)
			}
		}}
		outcome(t, recordHost(t, s, measuredOf(chosenDigest, true)), Done, "")
		<-over
		if got := provenOf(t, s); got.ExecutableSHA256 != otherDigest {
			t.Fatalf("held after the second: %+v", got)
		}
	})
}

// A measurement counts only with its written change, and a
// change that is not written leaves what was proven before it.
func TestAMeasurementCountsOnlyWithItsWrittenRecord(t *testing.T) {
	for name, row := range map[string]struct {
		fail   func(*world)
		counts bool
	}{
		"written": {func(*world) {}, true},
		"refused": {func(w *world) { w.save = errPort }, false},
		"unknown": {func(w *world) { w.publish = errPort }, false},
	} {
		s, w := open(t, verified(t))
		enable(t, s)
		before := &settings.Controls{ExecutableSHA256: otherDigest}
		s.measured.held, s.measured.served = before, before
		seen := false
		row.fail(w)
		w.on = map[string]func(){"withdraw": func() { seen = provenOf(t, s).ExecutableSHA256 == chosenDigest }}
		recordHost(t, s, measuredOf(chosenDigest, true))
		if got := provenOf(t, s); !seen || (got != before) != row.counts {
			t.Errorf("%s: stated %t, held %+v", name, seen, got)
		}
	}
}

// A later measurement is its own to take back.
func TestAMeasurementIsTakenBackOnlyByItself(t *testing.T) {
	s, _ := open(t, verified(t))
	first := s.beside(measuredOf(chosenDigest, true))()
	second := s.beside(measuredOf(otherDigest, true))()
	first()
	if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != otherDigest {
		t.Fatalf("the later one was taken back: %+v", got)
	}
	second()
	if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != chosenDigest {
		t.Fatalf("held %+v", got)
	}
}

// The chosen Codex is checked by itself only where a measurement would be used and
// none of the file is held.
func TestUnprovenNamesTheChosenCodexOnlyWhereAMeasurementIsWanted(t *testing.T) {
	saved := overARoute(t)
	want := settings.Codex{ExecutablePath: "/x/codex", ExecutableSHA256: chosenDigest}
	owing := func(ask func() bool) *Service {
		s, _ := open(t, saved)
		if _, err := s.Owe(t.Context(), OweCommand{Unfinished: ask}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if off, _ := open(t, saved); off.unproven(saved) != nil {
		t.Fatal("asked where nothing would use it")
	}
	// Without the switch only an unfinished task asks, and it is read once.
	asked := 0
	owed := owing(func() bool { asked++; return true })
	for range 2 {
		if got := owed.unproven(saved); got == nil || *got != want {
			t.Fatalf("owed %+v", got)
		}
	}
	if none := owing(func() bool { return false }); asked != 1 || none.unproven(saved) != nil {
		t.Fatal("read", asked)
	}
	on := owing(func() bool { t.Error("the journal was read where the switch is on"); return false })
	enable(t, on)
	if got := on.unproven(saved); got == nil || *got != want {
		t.Fatalf("enabled %+v", got)
	}
	for name, without := range map[string]*document.Object{
		"no document": nil, "no route": chosenCodex(t), "disproven": saved.With("nativeHosts.codex.localVerification", nil),
	} {
		if got := on.unproven(without); got != nil {
			t.Fatal(name, got)
		}
	}
	on.beside(measuredOf(otherDigest, true))()
	if on.unproven(saved) == nil {
		t.Fatal("another file's measurement counted")
	}
	on.beside(measuredOf(chosenDigest, true))()
	if got := on.unproven(saved); got != nil {
		t.Fatal("asked again", got)
	}
}

// A publication that nobody acknowledged carried nothing.
func TestAMeasurementIsCarriedOnlyByAnAcknowledgedPublication(t *testing.T) {
	s, w := open(t, verified(t))
	behind(s, "a")
	w.gone = true
	if _, err := s.Publish(t.Context(), PublishCommand{}); err != nil || w.carried == nil || !s.behind() {
		t.Fatal("a publication to nobody counted", err)
	}
	w.gone = false
	if _, err := s.Publish(t.Context(), PublishCommand{}); err != nil || s.behind() {
		t.Fatal("an acknowledged publication did not count", err)
	}
}
