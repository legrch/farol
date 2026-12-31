//go:build !darwin && !linux

package filesystem

// No weak rename fallback or native mutation qualification exists elsewhere.
func nativeMutationFS() mutationFS { return nil }
