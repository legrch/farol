//go:build !darwin && !linux

package stage

import (
	"testing"

	"github.com/legrch/farol/pkg/profile"
)

func TestUnsupportedHostLendsAndClosesNothing(t *testing.T) {
	if fd, root, err := duplicateDescriptor(nil); fd != -1 || root != (profile.Root{}) || code(err) != profile.Unsupported {
		t.Fatal("unsupported host lent", fd, root, err)
	}
	if err := closeDescriptor(3); code(err) != profile.Unsupported {
		t.Fatal("unsupported host closed", err)
	}
}
