package relay

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// policy narrows the published approval to the grant of one attachment: the read
// grant of the named workspaces, widened to write only when the first call asks
// for it and the approval already allows writing every one of them.
func (s *Service) policy(approval authority.Approval, ids []string, write bool) (authority.Policy, authority.Ownership, error) {
	policy, err := s.deps.Narrow(approval, ids, s.deps.ValidID, s.deps.Unavailable)
	if err != nil {
		return authority.Policy{}, authority.NoOwnership, err
	}
	if !write {
		return policy, authority.NoOwnership, nil
	}
	if !slices.Contains(approval.Capabilities, authority.Write) {
		return authority.Policy{}, authority.NoOwnership, s.deps.Unavailable()
	}
	for i, scope := range policy.Workspaces {
		approved, ok := authority.FindApproved(approval, scope.WorkspaceID)
		if !ok || approved.Access != authority.WriteAccess {
			return authority.Policy{}, authority.NoOwnership, s.deps.Unavailable()
		}
		policy.Workspaces[i].Access = authority.WriteAccess
	}
	policy.Capabilities = append(policy.Capabilities, authority.Write)
	return policy, authority.TaskOwnership, nil
}
