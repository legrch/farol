//go:build darwin || linux

package socket

import (
	"os"
	"testing"
)

// Only a peer named as the current user is admitted, on a real connection.
func TestAdmittedPeerRefusesAnyoneElse(t *testing.T) {
	connection := sameUserPair(t)
	current := uint32(os.Getuid())
	for name, c := range map[string]struct {
		uid   uint32
		named bool
		want  bool
	}{
		"current": {current, true, true},
		"foreign": {current + 1, true, false},
		"unnamed": {current, false, false},
	} {
		if got := admittedPeer(connection, func(int) (uint32, bool) { return c.uid, c.named }); got != c.want {
			t.Errorf("%s: admitted = %v", name, got)
		}
	}
}
