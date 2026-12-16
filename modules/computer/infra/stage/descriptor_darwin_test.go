//go:build darwin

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
	computer, _, err := q.Roots()
	if err != nil || root != computer {
		t.Fatal("root not the retained Computer root", err)
	}
	if err := closeDescriptor(fd); err != nil {
		t.Fatal(err)
	}
	if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
		t.Fatal("descriptor left open")
	}
	if err := closeDescriptor(fd); code(err) != profile.CleanupUnknown {
		t.Fatal("lost close not reported", err)
	}
	if fd, _, err := duplicateDescriptor(nil); fd != -1 || code(err) != profile.Unavailable {
		t.Fatal("missing profile lent", fd, err)
	}
}
