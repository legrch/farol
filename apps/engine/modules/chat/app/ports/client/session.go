package client

// SessionGuard is the held claim of one fresh session. Verify reports whether
// everything that was claimed is still the claimed thing.
type SessionGuard interface {
	Verify() error
}
