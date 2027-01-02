package authority

// FilePolicy selects the meaning of an owner-approved root. It is a trusted
// composition value, not an argument a tool caller may use to grant itself access.
// RootScopedFiles has no implicit filename/credential exclusions. It does not
// promise inode-level secrecy through another allowed hardlink. Existing explicit
// restrictions still apply until the owner replaces them through normal approval.
// Neither mode grants a root, writes, commands, network, or replay permission.
type FilePolicy string

const (
	// The zero value preserves the behavior of existing grants/composition.
	LegacyProtectedFiles FilePolicy = ""
	RootScopedFiles      FilePolicy = "approved-roots-v1"
)

func (p FilePolicy) Valid() bool {
	return p == LegacyProtectedFiles || p == RootScopedFiles
}

// ReadOnly reduces a published approval to the read-only grant of a preview
// over the named workspaces. Anything else is not ok.
func ReadOnly(a Approval, ids []string, valid func(string) bool) (Policy, bool) {
	hasList, hasRead := false, false
	for _, capability := range a.Capabilities {
		hasList = hasList || capability == List
		hasRead = hasRead || capability == Read
	}
	if !hasList || !hasRead || len(ids) < 1 || len(ids) > 32 {
		return Policy{}, false
	}
	policy := Policy{
		FilePolicy:   a.FilePolicy,
		Capabilities: []Capability{List, Read},
		Network:      NoNetwork,
		Commands:     NoCommands,
		ExpiresAt:    a.ExpiresAt,
	}
	selected := make(map[string]bool)
	for _, id := range ids {
		if !valid(id) || selected[id] {
			return Policy{}, false
		}
		selected[id] = true
		found := false
		for _, w := range a.Workspaces {
			if w.WorkspaceID == id {
				policy.Workspaces = append(policy.Workspaces, Scope{
					WorkspaceID: id,
					Root:        w.Root,
					Mode:        Subtree,
					Access:      ReadAccess,
				})
				found = true
				break
			}
		}
		if !found {
			return Policy{}, false
		}
	}
	for _, e := range a.ExcludedPaths {
		if selected[e.WorkspaceID] {
			policy.ExcludedPaths = append(policy.ExcludedPaths, e)
		}
	}
	return policy, true
}
