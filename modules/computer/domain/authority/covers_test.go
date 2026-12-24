package authority

import (
	"testing"
	"time"
)

// approval is one writable, checked folder with an exclusion and every command.
func approval() Approval {
	return Approval{
		OwnerID: "owner", ComputerID: "computer", Generation: 3, FilePolicy: RootScopedFiles,
		Workspaces: []ApprovedWorkspace{{WorkspaceID: "a", Root: "/a", Access: WriteAccess, RootIdentity: RootIdentity{Device: "1", Inode: "2"},
			GitHistoryApproved: true, ShellVerified: true}},
		ExcludedPaths: []Exclusion{{WorkspaceID: "a", Path: "/a/x", RestrictionSource: ComputerApprovalSource}},
		Capabilities:  []Capability{List, Read, Search, Verify, Shell, Write},
		Network:       ApprovedNetwork, Commands: WorkspaceCommands, ExpiresAt: time.UnixMilli(2000),
	}
}

func TestCoversWhatGrantsNoLess(t *testing.T) {
	for name, row := range map[string]struct {
		// change makes the second approval from the first.
		change func(*Approval)
		// covered: the first covers the second, and the second the first.
		covered, back bool
	}{
		"the same":           {func(*Approval) {}, true, true},
		"a later generation": {func(a *Approval) { a.Generation++ }, true, true},
		"a folder gone":      {func(a *Approval) { a.Workspaces, a.ExcludedPaths = nil, nil }, true, false},
		"read for write":     {func(a *Approval) { a.Workspaces[0].Access = ReadAccess }, true, false},
		"a new exclusion": {func(a *Approval) {
			a.ExcludedPaths = append(a.ExcludedPaths, Exclusion{WorkspaceID: "a", Path: "/a/y"})
		}, true, false},
		"no Shell evidence":     {func(a *Approval) { a.Workspaces[0].ShellVerified = false }, true, false},
		"no Git history":        {func(a *Approval) { a.Workspaces[0].GitHistoryApproved = false }, true, false},
		"a capability less":     {func(a *Approval) { a.Capabilities = a.Capabilities[:5] }, true, false},
		"a shorter expiry":      {func(a *Approval) { a.ExpiresAt = time.UnixMilli(1000) }, true, false},
		"commands off":          {func(a *Approval) { a.Commands = NoCommands }, true, false},
		"verification only":     {func(a *Approval) { a.Commands = VerificationCommands }, true, false},
		"network off":           {func(a *Approval) { a.Network = NoNetwork }, true, false},
		"another file mode":     {func(a *Approval) { a.FilePolicy = LegacyProtectedFiles }, false, false},
		"another folder object": {func(a *Approval) { a.Workspaces[0].RootIdentity.Inode = "3" }, false, false},
		"another root":          {func(a *Approval) { a.Workspaces[0].Root, a.ExcludedPaths = "/a/x", nil }, false, false},
		"other Git metadata":    {func(a *Approval) { a.Workspaces[0].GitMetadata = &GitMetadata{} }, false, false},
		"another computer":      {func(a *Approval) { a.ComputerID = "other" }, false, false},
		"another owner":         {func(a *Approval) { a.OwnerID = "other" }, false, false},
	} {
		first, second := approval(), approval()
		row.change(&second)
		if Covers(first, second) != row.covered || Covers(second, first) != row.back {
			t.Error(name, Covers(first, second), Covers(second, first))
		}
	}
}
