package access

// Answer describes one operation in this engine lifetime.
type Answer struct {
	OperationID string
	State       string
	Step        string
	Code        string
	WorkspaceID string
	Reconnected bool
	LeftStopped bool
	Saved       bool
}
