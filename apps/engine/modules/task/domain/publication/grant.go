package publication

import "time"

// Grant is the part of a Computer approval a Task source is joined with.
type Grant struct {
	FullShell, JournalOnly bool
	Generation             uint64
	ExpiresAt              time.Time
	Workspaces             []GrantWorkspace
	// Excluded names each workspace that carries an excluded path.
	Excluded []string
}

// GrantWorkspace is one approved workspace. GitCommonDirectory is empty
// without approved Git metadata.
type GrantWorkspace struct {
	WorkspaceID, Root, Access, GitCommonDirectory string
	HistoryApproved                               bool
}

// AgentProject names the route whose current slot is being checked.
type AgentProject struct {
	OwnerID                                        string
	Generation                                     uint64
	WorkspaceID, Root, GitCommonDirectory, Sandbox string
	// Stored asks only whether what is stored of work there may be told.
	Stored bool
}

// AgentAccess is the live participant decision for one selected folder.
type AgentAccess struct {
	Commands                       string
	Allowed, Read, Write, Excluded bool
	// Stored lets what is stored of work in the folder be told.
	Stored bool
}

func (a AgentAccess) CanRead() bool {
	return a.Read && !a.Excluded
}

func (a AgentAccess) Covers(sandbox string) bool {
	return a.Allowed && a.Commands == "full" && a.CanRead() &&
		(sandbox == "read-only" || sandbox == "workspace-write" && a.Write)
}
