package access

// Answer describes one operation in this engine lifetime.
type Answer struct {
	OperationID, State, Step, Code, WorkspaceID string
	Reconnected, LeftStopped                    bool
}
