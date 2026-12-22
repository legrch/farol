//go:build darwin || linux

package stage

import (
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/profile"
)

func TestDescriptorDuplicatesTheComputerRootAndClosesIt(t *testing.T) {
	q, _ := qualifiedFixture(t)
	fd, root, err := duplicateDescriptor(q)
	if err != nil {
		t.Fatal(err)
	}
	// The real duplicate is closed exactly once: by the assertion below, or
	// by this cleanup when the test fails before it.
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = closeDescriptor(fd)
		}
	})
	computer, _, err := q.Roots()
	if err != nil || root != computer {
		t.Fatal("root not the retained Computer root", err)
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
		t.Fatal("duplicate not open", err)
	}
	closed = true
	if err := closeDescriptor(fd); err != nil {
		t.Fatal(err)
	}
	// A close the kernel refuses maps to an unknown cleanup; -1 is never a
	// descriptor, so no unrelated one can be closed.
	if err := closeDescriptor(-1); code(err) != profile.CleanupUnknown {
		t.Fatal("lost close not reported", err)
	}
	if fd, _, err := duplicateDescriptor(nil); fd != -1 || code(err) != profile.Unavailable {
		t.Fatal("missing profile lent", fd, err)
	}
}
