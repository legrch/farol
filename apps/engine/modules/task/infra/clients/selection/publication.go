package selection

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

// Published shapes one joined publication as a current snapshot of this adapter.
// It names no host or scratch directory until a current read binds them. An
// absent publication stays absent.
func Published(in *publication.Publication) *AuthoritySnapshot {
	if in == nil {
		return nil
	}
	x := Selection{
		FullShell:         in.FullShell,
		Binding:           in.Binding,
		ExecutablePath:    in.ExecutablePath,
		ExecutableSHA256:  in.ExecutableSHA256,
		SocketPath:        in.SocketPath,
		ExpectedCodexHome: in.ExpectedCodexHome,
		Protocol:          in.Protocol,
		SchemaSHA256:      in.SchemaSHA256,
		Sandbox:           in.Sandbox,
		ApprovalPolicy:    in.ApprovalPolicy,
		GrantedAt:         in.GrantedAt,
		ExpiresAt:         in.ExpiresAt,
	}
	out := &AuthoritySnapshot{
		State:                      AuthorityReady,
		Selection:                  x,
		HostGeneration:             in.HostGeneration,
		ComputerGeneration:         in.ComputerGeneration,
		GrantHostGeneration:        in.GrantHostGeneration,
		GrantComputerGeneration:    in.GrantComputerGeneration,
		Approved:                   true,
		Access:                     WorkspaceAccess(in.Access),
		Measured:                   in.Measured,
		VerifiedWorkspaceID:        in.VerifiedWorkspaceID,
		VerifiedComputerGeneration: in.VerifiedComputerGeneration,
		Handoff: HandoffQualification{
			ExecutablePath:           in.ExecutablePath,
			ExecutableSHA256:         in.ExecutableSHA256,
			Protocol:                 in.Protocol,
			SchemaSHA256:             in.SchemaSHA256,
			HostGeneration:           in.HostGeneration,
			ProjectBoundCreateStatus: true,
		},
	}
	if in.JournalOnly {
		out.State, out.Approved = AuthorityJournal, false
		return out
	}
	if q := in.Followup; q != nil {
		out.Followup = FollowupQualification{
			Selection: x,
			Witness: FollowupSchemaWitness{
				Kind:             q.Kind,
				Protocol:         q.Protocol,
				BaseSchemaSHA256: q.BaseSchemaSHA256,
				SchemaSHA256:     q.SchemaSHA256,
			},
		}
	}
	if q := in.Message; q != nil {
		out.Message = MessageQualification{
			Selection: x,
			Witness: MessageSchemaWitness{
				Kind:             q.Kind,
				Protocol:         q.Protocol,
				BaseSchemaSHA256: q.BaseSchemaSHA256,
				SchemaSHA256:     q.SchemaSHA256,
			},
		}
	}
	if q := in.Interrupt; q != nil {
		out.Interrupt = InterruptQualification{
			Selection: x,
			Witness: InterruptSchemaWitness{
				Kind:             q.Kind,
				Protocol:         q.Protocol,
				BaseSchemaSHA256: q.BaseSchemaSHA256,
				SchemaSHA256:     q.SchemaSHA256,
			},
		}
	}
	return out
}
