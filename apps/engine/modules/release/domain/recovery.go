package domain

// Build is measured accepted bundle identity, never a version-label-only claim.
type Build struct {
	Digest  string
	Version string
	BuildID string
}

type Operation struct {
	ID     string
	Source Build
	Target Build
}

type Journal struct {
	Operation Operation
	Phase     string
}

type Helper struct {
	PID          int64
	ProcessStart string // empty means unavailable, not invented or wildcard
}
