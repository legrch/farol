package selection

import (
	"testing"
	"time"
)

func TestWithRouteRebindsHostScratchAndFollowupTogether(t *testing.T) {
	original := *Published(publicationValues())
	got := original.WithRoute("host", "/scratch")
	want := original
	want.Selection.Binding.HostID, want.Selection.ScratchRoot = "host", "/scratch"
	want.Followup.Selection = want.Selection
	if got != want || original.Selection.ScratchRoot != "" {
		t.Fatalf("route %+v", got)
	}
	// A witness bound to another selection is never repaired by the route.
	for name, cross := range map[string]func(*Selection){
		"unbound": func(s *Selection) { *s = Selection{} },
		"socket":  func(s *Selection) { s.SocketPath = "/run/other" },
		"model":   func(s *Selection) { s.Binding.Model = "other" },
		"grant":   func(s *Selection) { s.GrantedAt = s.GrantedAt.Add(time.Second) },
	} {
		crossed := original
		cross(&crossed.Followup.Selection)
		if got = crossed.WithRoute("host", "/scratch"); got.Followup != crossed.Followup || got.Selection != want.Selection {
			t.Fatalf("%s witness %+v", name, got)
		}
	}
	original.Followup = FollowupQualification{}
	if got = original.WithRoute("host", "/scratch"); got.Followup != (FollowupQualification{}) {
		t.Fatal("absent follow-up was invented")
	}
}

// A grant of stop covers the whole selection, so a route or scratch named later
// moves it too; one bound elsewhere is left for check to refuse.
func TestWithRouteMovesABoundInterruptWitness(t *testing.T) {
	granted := authoritySnapshot()
	granted.Interrupt = authorityInterrupt(granted.Selection)
	if moved := granted.WithRoute("other-host", "/other/scratch"); moved.Interrupt.Selection != moved.Selection || moved.Selection == granted.Selection || Check(moved) != nil {
		t.Fatal("bound witness was crossed")
	}
	crossed := granted
	crossed.Interrupt.Selection.SocketPath = "/other/socket"
	if moved := crossed.WithRoute("other-host", "/other/scratch"); moved.Interrupt != crossed.Interrupt {
		t.Fatal("unbound witness was repaired")
	}
	absent := granted
	absent.Interrupt = InterruptQualification{}
	if moved := absent.WithRoute("other-host", "/other/scratch"); moved.Interrupt != (InterruptQualification{}) {
		t.Fatal("absent interrupt was invented")
	}
}
