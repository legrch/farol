package codex

import (
	"github.com/legrch/farol/modules/task/app/ports/peer"
)

// Published shapes one joined publication as a current snapshot of this adapter.
// It names no host or scratch directory until a current read binds them. An
// absent publication stays absent.
func Published(in *peer.TaskPublication) *AuthoritySnapshot {
	if in == nil {
		return nil
	}
	x := Selection{
		Binding:        in.Binding,
		ExecutablePath: in.ExecutablePath, ExecutableSHA256: in.ExecutableSHA256,
		SocketPath: in.SocketPath, ExpectedCodexHome: in.ExpectedCodexHome,
		Protocol: in.Protocol, SchemaSHA256: in.SchemaSHA256,
		Sandbox: in.Sandbox, ApprovalPolicy: in.ApprovalPolicy, GrantedAt: in.GrantedAt, ExpiresAt: in.ExpiresAt,
	}
	out := &AuthoritySnapshot{
		State: AuthorityReady, Selection: x,
		HostGeneration: in.HostGeneration, ComputerGeneration: in.ComputerGeneration,
		GrantHostGeneration: in.GrantHostGeneration, GrantComputerGeneration: in.GrantComputerGeneration,
		Approved: true, Access: WorkspaceAccess(in.Access),
		VerifiedWorkspaceID: in.VerifiedWorkspaceID, VerifiedComputerGeneration: in.VerifiedComputerGeneration,
		Handoff: HandoffQualification{ExecutablePath: in.ExecutablePath, ExecutableSHA256: in.ExecutableSHA256,
			Protocol: in.Protocol, SchemaSHA256: in.SchemaSHA256, HostGeneration: in.HostGeneration, ProjectBoundCreateStatus: true},
	}
	if q := in.Followup; q != nil {
		out.Followup = FollowupQualification{Selection: x, Witness: FollowupSchemaWitness{
			Kind: q.Kind, Protocol: q.Protocol, BaseSchemaSHA256: q.BaseSchemaSHA256, SchemaSHA256: q.SchemaSHA256,
		}}
	}
	return out
}

// WithRoute binds the host and private scratch of one current read. A bound
// follow-up witness covers the whole selection, so it moves with them; any
// other witness is left as it was for check to judge.
func (s AuthoritySnapshot) WithRoute(hostID, scratch string) AuthoritySnapshot {
	bound := s.Followup.Selection == s.Selection
	s.Selection.Binding.HostID, s.Selection.ScratchRoot = hostID, scratch
	if bound {
		s.Followup.Selection = s.Selection
	}
	return s
}
