package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// overARoute is a saved document with a task route over the checked Codex at /x/codex.
func overARoute(t *testing.T) *document.Object {
	t.Helper()
	return chosenCodex(t).With("nativeHosts.taskRoute", route(t, "1"))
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
