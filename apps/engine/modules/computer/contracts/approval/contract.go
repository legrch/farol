// Package approval publishes the part of one Computer approval a neighbor joins
// its own selection with. It is a copy of saved metadata, never a grant of
// execution.
package approval

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Workspace is one approved workspace. GitCommonDirectory is empty without
// approved Git metadata.
type Workspace struct {
	WorkspaceID, Root, Access, GitCommonDirectory string
	HistoryApproved                               bool
}

type Response struct {
	Generation uint64
	ExpiresAt  time.Time
	Workspaces []Workspace
	// Excluded names each workspace that carries an excluded path.
	Excluded []string
}

// saved is one saved approval, which hands out its own copy.
type saved interface{ Clone() authority.Approval }

// Project copies one approval, keeping its order and its duplicates.
func Project(approval saved) Response {
	in := approval.Clone()
	out := Response{Generation: in.Generation, ExpiresAt: in.ExpiresAt}
	for _, w := range in.Workspaces {
		git := ""
		if w.GitMetadata != nil {
			git = w.GitMetadata.CommonDirectory
		}
		out.Workspaces = append(out.Workspaces, Workspace{WorkspaceID: w.WorkspaceID, Root: w.Root, Access: string(w.Access), GitCommonDirectory: git, HistoryApproved: w.GitHistoryApproved})
	}
	for _, x := range in.ExcludedPaths {
		out.Excluded = append(out.Excluded, x.WorkspaceID)
	}
	return out
}
