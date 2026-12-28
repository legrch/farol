package publication

import "time"

// Grant is the part of a Computer approval a Task source is joined with.
type Grant struct {
	Generation uint64
	ExpiresAt  time.Time
	Workspaces []GrantWorkspace
	// Excluded names each workspace that carries an excluded path.
	Excluded []string
}

// GrantWorkspace is one approved workspace. GitCommonDirectory is empty
// without approved Git metadata.
type GrantWorkspace struct {
	WorkspaceID, Root, Access, GitCommonDirectory string
	HistoryApproved                               bool
}
