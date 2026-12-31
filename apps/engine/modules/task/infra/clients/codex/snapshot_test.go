package codex

import (
	"testing"
	"time"
)

func TestWithScratchIdentityKeepsABoundFollowupWitnessBound(t *testing.T) {
	plain := AuthoritySnapshot{Selection: testSelection()}
	pinned := plain.WithScratchIdentity(7, 4)
	if pinned.Selection.ScratchDevice != 7 || pinned.Selection.ScratchInode != 4 || pinned.Followup != (FollowupQualification{}) || plain.Selection.ScratchInode != 0 {
		t.Fatal("identity was not named on the copy alone", pinned)
	}
	bound := plain
	bound.Followup = FollowupQualification{Selection: bound.Selection, Witness: FollowupSchemaWitness{Kind: FollowupSchemaKind}}
	if pinned = bound.WithScratchIdentity(7, 4); pinned.Followup.Selection != pinned.Selection {
		t.Fatal("bound witness was crossed")
	}
	crossed := bound
	crossed.Followup.Selection.SocketPath = "/other/socket"
	if pinned = crossed.WithScratchIdentity(7, 4); pinned.Followup != crossed.Followup {
		t.Fatal("unbound witness was repaired")
	}
}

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
func TestRouteAndScratchMoveABoundInterruptWitness(t *testing.T) {
	granted := authoritySnapshot()
	granted.Interrupt = authorityInterrupt(granted.Selection)
	for name, move := range map[string]func(AuthoritySnapshot) AuthoritySnapshot{
		"route":   func(s AuthoritySnapshot) AuthoritySnapshot { return s.WithRoute("other-host", "/other/scratch") },
		"scratch": func(s AuthoritySnapshot) AuthoritySnapshot { return s.WithScratchIdentity(7, 4) },
	} {
		if moved := move(granted); moved.Interrupt.Selection != moved.Selection || moved.Selection == granted.Selection || moved.check() != nil {
			t.Fatal(name, "bound witness was crossed")
		}
		crossed := granted
		crossed.Interrupt.Selection.SocketPath = "/other/socket"
		if moved := move(crossed); moved.Interrupt != crossed.Interrupt {
			t.Fatal(name, "unbound witness was repaired")
		}
		absent := granted
		absent.Interrupt = InterruptQualification{}
		if moved := move(absent); moved.Interrupt != (InterruptQualification{}) {
			t.Fatal(name, "absent interrupt was invented")
		}
	}
}
