package client

// SessionGuard is the held claim of one fresh session. Verify reports whether
// everything that was claimed is still the claimed thing.
type SessionGuard interface {
	Verify() error
}

// ProcessHistory reports whether an earlier command left its outcome unknown.
type ProcessHistory interface {
	Interrupted() bool
}

type IDs interface {
	NewID() (string, error)
}
