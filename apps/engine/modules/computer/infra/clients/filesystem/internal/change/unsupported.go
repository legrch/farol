//go:build !darwin && !linux

package change

// No weak rename fallback or native mutation qualification exists elsewhere.
func nativeMutationFS() mutationFS { return nil }
