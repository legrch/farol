package intent

import "github.com/legrch/farol/apps/engine/modules/computer/domain/authority"

// Policy narrows a published approval to the read-only grant of a preview over
// the named workspaces. Anything else is unavailable.
func Policy(a authority.Approval, ids []string, valid func(string) bool, unavailable func() error) (authority.Policy, error) {
	hasList, hasRead := false, false
	for _, capability := range a.Capabilities {
		hasList = hasList || capability == authority.List
		hasRead = hasRead || capability == authority.Read
	}
	if !hasList || !hasRead || len(ids) < 1 || len(ids) > 32 {
		return authority.Policy{}, unavailable()
	}
	policy := authority.Policy{FilePolicy: a.FilePolicy, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: a.ExpiresAt}
	selected := make(map[string]bool)
	for _, id := range ids {
		if !valid(id) || selected[id] {
			return authority.Policy{}, unavailable()
		}
		selected[id] = true
		found := false
		for _, w := range a.Workspaces {
			if w.WorkspaceID == id {
				policy.Workspaces = append(policy.Workspaces, authority.Scope{WorkspaceID: id, Root: w.Root, Mode: authority.Subtree, Access: authority.ReadAccess})
				found = true
				break
			}
		}
		if !found {
			return authority.Policy{}, unavailable()
		}
	}
	for _, e := range a.ExcludedPaths {
		if selected[e.WorkspaceID] {
			policy.ExcludedPaths = append(policy.ExcludedPaths, e)
		}
	}
	return policy, nil
}
