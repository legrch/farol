package client

// SessionClaim is the held claim of one fresh session. Verify reports whether
// everything that was claimed is still the claimed thing.
type SessionClaim interface {
	Verify() error
}
