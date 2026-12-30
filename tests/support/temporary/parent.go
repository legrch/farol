//go:build darwin || linux

// Package temporary names the directory native tests make their roots in.
package temporary

import goruntime "runtime"

// Parent is the system's shared temporary directory, whatever TMPDIR
// says; the connector makes its roots there.
func Parent() string {
	if goruntime.GOOS == "darwin" {
		return "/private/tmp"
	}
	return "/tmp"
}
