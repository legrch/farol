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
