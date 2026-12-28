package domain

// HelperRequest describes the existing installed-helper input. Parsing it grants
// no filesystem, process, lease, journal or installation authority.
type HelperRequest struct {
	Schema, Action, Home, OperationID string
	Source, Target                    HelperBuild
	Drain                             HelperDrain
	PID                               int64
	ProcessStart                      string
	WaitSeconds                       int
	Relaunch                          bool
	RelaunchPresentation              *string
	InstallLocation                   *string
	Predecessor                       *HelperPredecessor
	LeaseIdentity                     *HelperIdentity
	// StagedIdentity is the bundle pinned by the engine before dispatch.
	StagedIdentity HelperIdentity
	StagedBirth    string
}

// Clone shares no pointer with its source, so an owner can keep a request that
// the caller cannot change afterwards.
func (r HelperRequest) Clone() HelperRequest {
	if r.RelaunchPresentation != nil {
		v := *r.RelaunchPresentation
		r.RelaunchPresentation = &v
	}
	if r.InstallLocation != nil {
		v := *r.InstallLocation
		r.InstallLocation = &v
	}
	if r.Predecessor != nil {
		v := *r.Predecessor
		r.Predecessor = &v
	}
	if r.LeaseIdentity != nil {
		v := *r.LeaseIdentity
		r.LeaseIdentity = &v
	}
	return r
}

// Same compares every field of two requests, including the values behind each
// optional pointer: where they were allocated says nothing.
func (r HelperRequest) Same(other HelperRequest) bool {
	if (r.RelaunchPresentation == nil) != (other.RelaunchPresentation == nil) || r.RelaunchPresentation != nil && *r.RelaunchPresentation != *other.RelaunchPresentation {
		return false
	}
	if (r.InstallLocation == nil) != (other.InstallLocation == nil) || r.InstallLocation != nil && *r.InstallLocation != *other.InstallLocation {
		return false
	}
	if (r.Predecessor == nil) != (other.Predecessor == nil) || r.Predecessor != nil && *r.Predecessor != *other.Predecessor {
		return false
	}
	if (r.LeaseIdentity == nil) != (other.LeaseIdentity == nil) || r.LeaseIdentity != nil && *r.LeaseIdentity != *other.LeaseIdentity {
		return false
	}
	r.RelaunchPresentation, other.RelaunchPresentation = nil, nil
	r.InstallLocation, other.InstallLocation = nil, nil
	r.Predecessor, other.Predecessor = nil, nil
	r.LeaseIdentity, other.LeaseIdentity = nil, nil
	return r == other
}

type HelperBuild struct{ Digest, Version, BuildID string }

type HelperIdentity struct{ Device, Inode string }

type HelperDrain struct{ Status, AcceptedSource, AcceptedTarget string }

type HelperPredecessor struct {
	Kind, StartedAt, LastQuitSHA256 string
	StateIdentity                   HelperIdentity
}

// HelperSelfIdentity is the original helper's own measured identity, supplied
// by trusted native composition. It is never the parent identity from input.
type HelperSelfIdentity struct {
	PID          int64
	ProcessStart string
}
