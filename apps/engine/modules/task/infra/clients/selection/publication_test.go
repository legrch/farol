package selection

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func publicationValues() *publication.Publication {
	granted := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	return &publication.Publication{
		Binding: task.Binding{
			Provider:   task.Codex,
			ProfileID:  "profile",
			ModelAlias: "alias",
			Effort:     "high",
		},
		ExecutablePath:             "/bin/codex",
		ExecutableSHA256:           "executable-sha",
		SocketPath:                 "/run/socket",
		ExpectedCodexHome:          "/home/codex",
		Protocol:                   "protocol",
		SchemaSHA256:               "handoff",
		Sandbox:                    "sandbox",
		ApprovalPolicy:             "policy",
		GrantedAt:                  granted,
		ExpiresAt:                  granted.Add(time.Hour),
		HostGeneration:             1,
		ComputerGeneration:         2,
		GrantHostGeneration:        3,
		GrantComputerGeneration:    4,
		VerifiedComputerGeneration: 5,
		VerifiedWorkspaceID:        "verified",
		Access:                     "read",
		Followup: &publication.Control{
			Kind:             "kind",
			Protocol:         "followup-protocol",
			BaseSchemaSHA256: "followup-base",
			SchemaSHA256:     "followup",
		},
	}
}

func TestPublishedMapsEveryValue(t *testing.T) {
	in := publicationValues()
	x := Selection{
		Binding:           in.Binding,
		ExecutablePath:    "/bin/codex",
		ExecutableSHA256:  "executable-sha",
		SocketPath:        "/run/socket",
		ExpectedCodexHome: "/home/codex",
		Protocol:          "protocol",
		SchemaSHA256:      "handoff",
		Sandbox:           "sandbox",
		ApprovalPolicy:    "policy",
		GrantedAt:         in.GrantedAt,
		ExpiresAt:         in.ExpiresAt,
	}
	want := AuthoritySnapshot{
		State:                      AuthorityReady,
		Selection:                  x,
		HostGeneration:             1,
		ComputerGeneration:         2,
		GrantHostGeneration:        3,
		GrantComputerGeneration:    4,
		Approved:                   true,
		Access:                     WorkspaceRead,
		VerifiedWorkspaceID:        "verified",
		VerifiedComputerGeneration: 5,
		Handoff: HandoffQualification{
			ExecutablePath:           "/bin/codex",
			ExecutableSHA256:         "executable-sha",
			Protocol:                 "protocol",
			SchemaSHA256:             "handoff",
			HostGeneration:           1,
			ProjectBoundCreateStatus: true,
		},
		Followup: FollowupQualification{
			Selection: x,
			Witness: FollowupSchemaWitness{
				Kind:             "kind",
				Protocol:         "followup-protocol",
				BaseSchemaSHA256: "followup-base",
				SchemaSHA256:     "followup",
			},
		},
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

func TestPublishedBindsTheMeasuredControlsToTheSelection(t *testing.T) {
	in := publicationValues()
	in.Message = &publication.Control{
		Kind:             MessageSchemaKind,
		Protocol:         "protocol",
		BaseSchemaSHA256: "handoff",
		SchemaSHA256:     "message",
	}
	in.Interrupt = &publication.Control{
		Kind:             InterruptSchemaKind,
		Protocol:         "protocol",
		BaseSchemaSHA256: "handoff",
		SchemaSHA256:     "interrupt",
	}
	got := Published(in)
	wantMessage := MessageQualification{
		Selection: got.Selection,
		Witness: MessageSchemaWitness{
			Kind:             MessageSchemaKind,
			Protocol:         "protocol",
			BaseSchemaSHA256: "handoff",
			SchemaSHA256:     "message",
		},
	}
	wantInterrupt := InterruptQualification{
		Selection: got.Selection,
		Witness: InterruptSchemaWitness{
			Kind:             InterruptSchemaKind,
			Protocol:         "protocol",
			BaseSchemaSHA256: "handoff",
			SchemaSHA256:     "interrupt",
		},
	}
	if got.Message != wantMessage || got.Interrupt != wantInterrupt {
		t.Fatalf("controls %+v %+v", got.Message, got.Interrupt)
	}
	// A route named later moves them with the selection they were bound to.
	routed := got.WithRoute("host", "/scratch")
	if routed.Message.Selection != routed.Selection || routed.Interrupt.Selection != routed.Selection {
		t.Fatalf("routed %+v", routed)
	}
}
