//go:build darwin || linux

package walk

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestRecheckBindingRefusesAReplacedRoot(t *testing.T) {
	d := rootfixture.Descriptor(t)
	fd, binding, err := OpenedRoot(d)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if binding.Physical != d.ApprovedRoot || RecheckBinding(d, binding) != nil {
		t.Fatalf("%+v", binding)
	}
	if err := os.Rename(d.Root, d.Root+"-old"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d.Root + "-old") })
	if err := os.Mkdir(d.Root, 0700); err != nil {
		t.Fatal(err)
	}
	rootfixture.Code(t, RecheckBinding(d, binding), "WORKSPACE_ROOT_CHANGED")
}
