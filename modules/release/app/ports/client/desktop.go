package client

// Desktop lifetime metadata grants observation custody, never update authority.
type DesktopLifetimeBuild struct {
	BuildID string
	Digest  string
	Version string
}

type DesktopLifetimeProcess struct {
	PID   int
	Start string
}

type DesktopLifetimeBinding struct {
	Schema      string
	OperationID string
	Action      string
	Location    string
	Source      DesktopLifetimeBuild
	Target      DesktopLifetimeBuild
	Predecessor DesktopLifetimeProcess
	Helper      DesktopLifetimeProcess
	Deadline    int64
}
