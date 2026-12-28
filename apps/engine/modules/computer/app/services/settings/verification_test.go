package settings

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

var chosenDigest, otherDigest = strings.Repeat("a", 64), strings.Repeat("d", 64)

var provenMessage = `,"taskControls":{"message":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + chosenDigest +
	`","schemaSha256":"` + otherDigest + `"}}`

// checked is a check of the Codex at path, with what it says of the controls.
func checked(path, digest, controls string) Asked {
	return Asked{Kind: hostKind, Now: "2030-01-01T00:00:00.000Z", Input: []byte(`{"executablePath":"` + path + `","executableSha256":"` + digest +
		`","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + strings.Repeat("b", 64) + `","buildId":"` + strings.Repeat("c", 64) + `","taskSource":null` + controls + `}`)}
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

func recordHost(t *testing.T, s *Service, asked Asked) Outcome {
	t.Helper()
	result, err := s.Record(t.Context(), RecordCommand{asked})
	if err != nil {
		t.Fatal(err)
	}
	return result.Outcome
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
	outcome(t, recordHost(t, off, checked("/x/codex", chosenDigest, provenMessage)), Done, "")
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
	outcome(t, recordHost(t, s, checked("/x/codex", chosenDigest, provenMessage)), Done, "")
	if got := w.carried; got == nil || got.ExecutableSHA256 != chosenDigest || got.Message == nil || got.Message.SchemaSHA256 != otherDigest || got.Interrupt != nil || s.behind() {
		t.Fatalf("published %+v", got)
	}
	// The same measurement again, and an input that says nothing, owe nothing.
	first := w.carried
	for _, same := range []Asked{checked("/x/codex", chosenDigest, provenMessage), checked("/x/codex", chosenDigest, ""),
		{Kind: "codexHostFailure", Input: []byte(`{"failure":"unreachable"}`)}} {
		if undo := s.stated(same)(); s.behind() || !provenOf(t, s).Same(first) || (undo == nil) != !strings.Contains(string(same.Input), "taskControls") {
			t.Fatal("moved by", string(same.Input))
		}
	}
	// A check that proves nothing withdraws what an earlier one proved, and still
	// says that this Codex was asked.
	outcome(t, recordHost(t, s, checked("/x/codex", chosenDigest, `,"taskControls":{}`)), Done, "")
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
				outcome(t, recordHost(t, s, checked("/x/codex", otherDigest, provenMessage)), Done, "")
			}()
			synctest.Wait()
			if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != chosenDigest {
				t.Errorf("held in the turn of the first: %+v", got)
			}
		}}
		outcome(t, recordHost(t, s, checked("/x/codex", chosenDigest, provenMessage)), Done, "")
		<-over
		if got := provenOf(t, s); got.ExecutableSHA256 != otherDigest {
			t.Fatalf("held after the second: %+v", got)
		}
	})
}

// A measurement counts only with its written change, whoever asked for that, and a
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
		for _, applied := range []bool{false, true} {
			s, w := open(t, verified(t))
			enable(t, s)
			before := &settings.Controls{ExecutableSHA256: otherDigest}
			s.measured.held, s.measured.served = before, before
			seen := false
			row.fail(w)
			w.on = map[string]func(){"withdraw": func() { seen = provenOf(t, s).ExecutableSHA256 == chosenDigest }}
			asked := checked("/x/codex", chosenDigest, provenMessage)
			if applied {
				apply, err := Changes{Settings: s}.Applied(capability.AuthorityChange(asked))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := apply(t.Context()); err != nil {
					t.Fatal(err)
				}
			} else {
				recordHost(t, s, asked)
			}
			if got := provenOf(t, s); !seen || (got != before) != row.counts {
				t.Errorf("%s applied %t: stated %t, held %+v", name, applied, seen, got)
			}
		}
	}
}

// A later measurement is its own to take back.
func TestAMeasurementIsTakenBackOnlyByItself(t *testing.T) {
	s, _ := open(t, verified(t))
	first := s.stated(checked("/x/codex", chosenDigest, provenMessage))()
	second := s.stated(checked("/x/codex", otherDigest, provenMessage))()
	first()
	if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != otherDigest {
		t.Fatalf("the later one was taken back: %+v", got)
	}
	second()
	if got := provenOf(t, s); got == nil || got.ExecutableSHA256 != chosenDigest {
		t.Fatalf("held %+v", got)
	}
}

// The desktop is asked to check by itself only where a measurement would be used and
// none of the chosen file is held.
func TestUnprovenNamesTheChosenCodexOnlyWhereAMeasurementIsWanted(t *testing.T) {
	saved := overARoute(t)
	want := settings.Codex{ExecutablePath: "/x/codex", ExecutableSHA256: chosenDigest}
	unproven := func(s *Service, d *document.Object) *settings.Codex {
		t.Helper()
		result, err := s.Unproven(t.Context(), UnprovenQuery{Document: d})
		if err != nil {
			t.Fatal(err)
		}
		return result.Codex
	}
	owing := func(ask func() bool) *Service {
		s, _ := open(t, saved)
		if _, err := s.Owe(t.Context(), OweCommand{Unfinished: ask}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if off, _ := open(t, saved); unproven(off, saved) != nil {
		t.Fatal("asked where nothing would use it")
	}
	// Without the switch only an unfinished task asks, and it is read once.
	asked := 0
	owed := owing(func() bool { asked++; return true })
	for range 2 {
		if got := unproven(owed, saved); got == nil || *got != want {
			t.Fatalf("owed %+v", got)
		}
	}
	if none := owing(func() bool { return false }); asked != 1 || unproven(none, saved) != nil {
		t.Fatal("read", asked)
	}
	on := owing(func() bool { t.Error("the journal was read where the switch is on"); return false })
	enable(t, on)
	if got := unproven(on, saved); got == nil || *got != want {
		t.Fatalf("enabled %+v", got)
	}
	for name, without := range map[string]*document.Object{
		"no document": nil, "no route": chosenCodex(t), "disproven": saved.With("nativeHosts.codex.localVerification", nil),
	} {
		if got := unproven(on, without); got != nil {
			t.Fatal(name, got)
		}
	}
	on.stated(checked("/x/codex", otherDigest, provenMessage))()
	if unproven(on, saved) == nil {
		t.Fatal("another file's measurement counted")
	}
	on.stated(checked("/x/codex", chosenDigest, provenMessage))()
	if got := unproven(on, saved); got != nil {
		t.Fatal("asked again", got)
	}
}

// A check nobody asked for is taken only of the chosen path and file, and never in
// the place of one already held. Nothing is written or withdrawn for it: the
// publication in force is told where one carries it, and no authority is asked.
func TestAPublicationTakesTheDesktopsOwnCheck(t *testing.T) {
	const empty = `,"taskControls":{}`
	good := checked("/x/codex", chosenDigest, empty).Input
	s, w := open(t, overARoute(t))
	s.deps.Publication = func(context.Context) (func(), string) {
		t.Error("the authority was taken for a measurement")
		return nil, ""
	}
	enable(t, s)
	measure := func(raw []byte) Outcome {
		t.Helper()
		result, err := s.Publish(t.Context(), PublishCommand{Measured: raw})
		if err != nil {
			t.Fatal(err)
		}
		return result.Outcome
	}
	before, err := s.Snapshot(t.Context(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{
		"another path":     checked("/y/codex", chosenDigest, empty).Input,
		"another digest":   checked("/x/codex", otherDigest, empty).Input,
		"another version":  []byte(strings.Replace(string(good), "1.2.3", "1.2.4", 1)),
		"another protocol": []byte(strings.Replace(string(good), "codex-app-server/v2", "codex-app-server/v3", 1)),
		"another schema":   []byte(strings.Replace(string(good), strings.Repeat("b", 64), strings.Repeat("d", 64), 1)),
		"no controls":      checked("/x/codex", chosenDigest, "").Input,
		"not a check":      []byte(`{}`),
		"not JSON":         []byte(`{`),
		"empty":            {},
	} {
		if got := measure(raw); got.Status != Refused || got.Code != codeInvalid || got.Sequence != before.Sequence || provenOf(t, s) != nil || w.order() != "" {
			t.Fatalf("%s: %+v, held %+v", name, got, provenOf(t, s))
		}
	}
	// Told to nobody, it waits for the next publication.
	w.gone = true
	got := measure(good)
	if got.Status != Done || got.Sequence <= before.Sequence || w.order() != "amend" || !s.behind() || w.carried == nil || !document.Same(w.published, before.Document) {
		t.Fatalf("not taken: %+v", got)
	}
	first := provenOf(t, s)
	if got := measure(good); got.Status != Refused || provenOf(t, s) != first || w.order() != "" {
		t.Fatalf("replaced what was held: %+v", got)
	}
	w.gone = false
	if _, err := s.Change(t.Context(), ChangeCommand{Edit: opensComputer}); err != nil || w.order() != "save amend" || s.behind() {
		t.Fatal("not told with the next write", err)
	}
}

// A check that no publication is to carry, or that cannot be told, is held and shown
// or refused, and withdraws nothing.
func TestAMeasurementIsToldOnlyWherePublicationsCarryIt(t *testing.T) {
	good := checked("/x/codex", chosenDigest, `,"taskControls":{}`).Input
	s, w := open(t, overARoute(t))
	if _, err := s.Owe(t.Context(), OweCommand{Unfinished: func() bool { return true }}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Snapshot(t.Context(), SnapshotQuery{})
	got, err := s.Publish(t.Context(), PublishCommand{Measured: good})
	if err != nil || got.Status != Done || got.Sequence <= before.Sequence || w.order() != "" || provenOf(t, s) == nil {
		t.Fatal("held for no publication", got, err)
	}
	s, w = open(t, overARoute(t))
	enable(t, s)
	w.amend = errPort
	before, _ = s.Snapshot(t.Context(), SnapshotQuery{})
	if got, err := s.Publish(t.Context(), PublishCommand{Measured: good}); err != nil || got.Status != Refused || got.Code != codeUnavailable || !s.behind() {
		t.Fatal("counted as carried", got, err)
	} else if got.Sequence <= before.Sequence || s.unproven(got.Document) != nil {
		// The desktop takes only a newer state, and asks for no second check.
		t.Fatal("held, and not shown", got, before.Sequence)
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
