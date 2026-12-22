package client

// MigrationGate serializes one coordinator; trusted composition owns the lock.
type MigrationGate interface {
	Lock()
	Unlock()
}
