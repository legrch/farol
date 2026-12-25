//go:build !darwin && !(linux && farol_linux_desk)

package move

// There is deliberately no production Linux renameat2 fallback.
func productionBackend() backend { return nil }
