//go:build darwin || linux

package container

import goruntime "runtime"

// temporaryParent is the system's shared temporary directory, whatever TMPDIR
// says; the connector makes its roots there.
func temporaryParent() string {
	if goruntime.GOOS == "darwin" {
		return "/private/tmp"
	}
	return "/tmp"
}
