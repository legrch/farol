//go:build darwin

package recovery

import (
	"testing"

	"golang.org/x/sys/unix"
)

// linkedArchiveCause is how the archive rename refuses a name behind a link.
const linkedArchiveCause = unix.ELOOP

// The per-user temporary directory is qualifiable unless a caller redirects
// TMPDIR below a shared directory.
func profileParent(*testing.T) string { return "" }

func unqualifiable(t *testing.T, err error) {
	t.Helper()
	t.Skipf("temporary directory ancestors are not qualifiable here: %v", err)
}
