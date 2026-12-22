//go:build darwin

package desktop

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// A foreign user, a failed read and an unknown layout are substituted at the
// system call: no other account is created.
func TestPeerUserReadsTheDarwinCredential(t *testing.T) {
	if connectorParent != "/private/tmp" {
		t.Fatal("macOS connector parent changed", connectorParent)
	}
	connection := sameUserPair(t)
	current := uint32(os.Getuid())
	for name, c := range map[string]struct {
		credential *unix.Xucred
		err        error
		want       bool
	}{
		"current":        {&unix.Xucred{Uid: current}, nil, true},
		"foreign":        {&unix.Xucred{Uid: current + 1}, nil, false},
		"failed read":    {&unix.Xucred{Uid: current}, unix.ENOTCONN, false},
		"unknown layout": {&unix.Xucred{Version: 1, Uid: current}, nil, false},
		"no credential":  {nil, nil, false},
	} {
		read := func(_, level, opt int) (*unix.Xucred, error) {
			if level != unix.SOL_LOCAL || opt != unix.LOCAL_PEERCRED {
				return nil, errors.New("another option")
			}
			return c.credential, c.err
		}
		if got := admittedPeer(connection, func(fd int) (uint32, bool) { return peerUser(fd, read) }); got != c.want {
			t.Errorf("%s: admitted = %v", name, got)
		}
	}
	if !admittedPeer(connection, systemPeer) {
		t.Fatal("the real same-user peer was refused")
	}
}
