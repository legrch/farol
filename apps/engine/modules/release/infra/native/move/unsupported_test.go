//go:build linux

package move

import (
	"testing"

	"github.com/legrch/farol/pkg/trace"

	"golang.org/x/sys/unix"
)

// Test-only injection. Production Linux constructors always refuse.
func disposableMove(l int, ln string, r int, rn string, exchange bool) error {
	flags := uint(unix.RENAME_NOREPLACE)
	if exchange {
		flags = unix.RENAME_EXCHANGE
	}
	return unix.Renameat2(l, ln, r, rn, flags)
}

func TestLinuxHasNoProductionBackend(t *testing.T) {
	if trace.On {
		t.Skip("the desk build has its own backend")
	}
	if b := productionBackend(); b != nil {
		t.Fatalf("unqualified platform gained a production backend: %T", b)
	}
}
