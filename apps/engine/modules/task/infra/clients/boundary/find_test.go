//go:build darwin || linux

package boundary

import (
	"errors"
	"os"
	"testing"
)

func TestControlSocketIsTheSocketItself(t *testing.T) {
	path := standSocket(t)
	found, err := SocketsOf(uint32(os.Getuid())).Find(path)
	if err != nil || found != socketNode(t, path) {
		t.Fatal(found, err)
	}
	if _, err := SocketsOf(uint32(os.Getuid()) + 1).Find(path); !errors.Is(err, ErrSocket) {
		t.Error("another owner: ", err)
	}
}

func TestControlSocketFollowsOnlyCodexsLink(t *testing.T) {
	for name, tc := range codexLinkCases {
		t.Run(name, func(t *testing.T) {
			l := linked(t, standSocket(t))
			sockets := SocketsOf(uint32(os.Getuid()))
			sockets.temporary = l.temporary
			tc.change(t, l, &sockets)
			found, err := sockets.Find(l.link)
			if !errors.Is(err, tc.want) {
				t.Fatal(found, err)
			}
			if tc.want == nil && found != socketNode(t, l.target) {
				t.Error(found)
			}
			if tc.want != nil && found != (ControlSocket{}) {
				t.Error(found)
			}
		})
	}
}
