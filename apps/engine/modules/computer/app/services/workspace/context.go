package workspace

import "context"

// Context uses list authority and checks one selected directory. It is not the
// recursive native list-context verb, a file inventory or an authority grant.
type ContextQuery struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
}

type ContextResult struct {
	OwnerID, SessionID, TaskID        string
	TaskEpoch                         uint64
	ParticipantID, TurnID             string
	Generation                        uint64
	CallID, WorkspaceID, RelativePath string
	Root                              string
	ApprovedRoot                      Root
	Scope                             string
	// Physical is the live root measured for this inspection; internal to
	// the service so one operation's phases stay on one directory.
	Physical Root
	// ApprovedPhysical is the approved ancestor's live identity (internal).
	ApprovedPhysical Root
	// WritableByOthers marks a root that other local users can write to.
	WritableByOthers bool
}

func (s *Service) Context(ctx context.Context, request ContextQuery) (*ContextResult, error) {
	return s.directoryContext(ctx, request, contextOptions{})
}

type Root struct{ Path, Device, Inode string }
