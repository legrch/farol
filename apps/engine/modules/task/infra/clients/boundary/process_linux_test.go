package boundary

import (
	"testing"

	"github.com/legrch/farol/tests/support/proxyfixture"
)

func TestChildPathIsFixed(t *testing.T) {
	if "PATH="+ChildPath != proxyfixture.Path {
		t.Fatal("proxy PATH changed", ChildPath)
	}
}

func TestDaemonTemporaryIsTheSharedOne(t *testing.T) {
	if daemonTemporary != proxyfixture.TemporaryRoot {
		t.Fatal("another temporary folder", daemonTemporary)
	}
}
