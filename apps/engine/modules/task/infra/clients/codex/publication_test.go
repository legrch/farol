package codex

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func publicationValues() *peer.TaskPublication {
	granted := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	return &peer.TaskPublication{
		Binding:        task.Binding{Provider: task.Codex, ProfileID: "profile", ModelAlias: "alias", Effort: "high"},
		ExecutablePath: "/bin/codex", ExecutableSHA256: "executable-sha", SocketPath: "/run/socket", ExpectedCodexHome: "/home/codex",
		Protocol: "protocol", SchemaSHA256: "handoff", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: granted, ExpiresAt: granted.Add(time.Hour),
		HostGeneration: 1, ComputerGeneration: 2, GrantHostGeneration: 3, GrantComputerGeneration: 4,
		VerifiedComputerGeneration: 5, VerifiedWorkspaceID: "verified", Access: "read",
		Followup: &peer.TaskPublicationFollowup{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSHA256: "followup-base", SchemaSHA256: "followup"},
	}
}

func TestPublishedMapsEveryValue(t *testing.T) {
	in := publicationValues()
	x := Selection{Binding: in.Binding, ExecutablePath: "/bin/codex", ExecutableSHA256: "executable-sha", SocketPath: "/run/socket",
		ExpectedCodexHome: "/home/codex", Protocol: "protocol", SchemaSHA256: "handoff", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: in.GrantedAt, ExpiresAt: in.ExpiresAt}
	want := AuthoritySnapshot{State: AuthorityReady, Selection: x, HostGeneration: 1, ComputerGeneration: 2,
		GrantHostGeneration: 3, GrantComputerGeneration: 4, Approved: true, Access: WorkspaceRead,
		VerifiedWorkspaceID: "verified", VerifiedComputerGeneration: 5,
		Handoff:  HandoffQualification{ExecutablePath: "/bin/codex", ExecutableSHA256: "executable-sha", Protocol: "protocol", SchemaSHA256: "handoff", HostGeneration: 1, ProjectBoundCreateStatus: true},
		Followup: FollowupQualification{Selection: x, Witness: FollowupSchemaWitness{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSHA256: "followup-base", SchemaSHA256: "followup"}},
	}
	if got := Published(in); got == nil || *got != want {
		t.Fatalf("snapshot %+v", got)
	}
	in.Followup = nil
	want.Followup = FollowupQualification{}
	if got := Published(in); got == nil || *got != want {
		t.Fatalf("snapshot without follow-up %+v", got)
	}
	if Published(nil) != nil {
		t.Fatal("absent publication became a snapshot")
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

func TestPublishedBindsTheMeasuredControlsToTheSelection(t *testing.T) {
	in := publicationValues()
	in.Message = &peer.TaskPublicationControl{Kind: MessageSchemaKind, Protocol: "protocol", BaseSchemaSHA256: "handoff", SchemaSHA256: "message"}
	in.Interrupt = &peer.TaskPublicationControl{Kind: InterruptSchemaKind, Protocol: "protocol", BaseSchemaSHA256: "handoff", SchemaSHA256: "interrupt"}
	got := Published(in)
	wantMessage := MessageQualification{Selection: got.Selection, Witness: MessageSchemaWitness{Kind: MessageSchemaKind, Protocol: "protocol", BaseSchemaSHA256: "handoff", SchemaSHA256: "message"}}
	wantInterrupt := InterruptQualification{Selection: got.Selection, Witness: InterruptSchemaWitness{Kind: InterruptSchemaKind, Protocol: "protocol", BaseSchemaSHA256: "handoff", SchemaSHA256: "interrupt"}}
	if got.Message != wantMessage || got.Interrupt != wantInterrupt {
		t.Fatalf("controls %+v %+v", got.Message, got.Interrupt)
	}
	// A route named later moves them with the selection they were bound to.
	routed := got.WithRoute("host", "/scratch")
	if routed.Message.Selection != routed.Selection || routed.Interrupt.Selection != routed.Selection {
		t.Fatalf("routed %+v", routed)
	}
}
