package socket

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// A foreign user, a failed read and a short read are substituted at the system
// call: no other account is created.
func TestPeerUserReadsTheLinuxCredential(t *testing.T) {
	if socketParent != "/tmp" {
		t.Fatal("Linux connector parent changed", socketParent)
	}
	connection := sameUserPair(t)
	current := uint32(os.Getuid())
	for name, c := range map[string]struct {
		uid  uint32
		size uint32
		err  error
		want bool
	}{
		"current":     {current, unix.SizeofUcred, nil, true},
		"foreign":     {current + 1, unix.SizeofUcred, nil, false},
		"failed read": {current, unix.SizeofUcred, unix.ENOTCONN, false},
		"short read":  {current, unix.SizeofUcred - 4, nil, false},
		"empty read":  {current, 0, nil, false},
	} {
		read := func(_, level, opt int, value *unix.Ucred, size *uint32) error {
			if level != unix.SOL_SOCKET || opt != unix.SO_PEERCRED || *size != unix.SizeofUcred {
				return errors.New("another option")
			}
			*value, *size = unix.Ucred{
				Pid: 1,
				Uid: c.uid,
			}, c.size
			return c.err
		}
		if got := admittedPeer(connection, func(fd int) (uint32, bool) { return peerUser(fd, read) }); got != c.want {
			t.Errorf("%s: admitted = %v", name, got)
		}
	}
	if !admittedPeer(connection, systemPeer) {
		t.Fatal("the real same-user peer was refused")
	}
}
