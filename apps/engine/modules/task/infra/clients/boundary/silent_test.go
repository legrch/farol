//go:build darwin || linux

package boundary

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// Silent is what lets a daemon be started, so only an absent socket or a refused
// connection may answer it.
func TestControlSocketIsSilentOnlyWhereNothingCanListen(t *testing.T) {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		change func(*testing.T, codexLink)
		want   bool
	}{
		"it listens":                 {func(*testing.T, codexLink) {}, false},
		"a dangling link":            {func(t *testing.T, l codexLink) { must(t, os.Remove(l.target)) }, true},
		"a link to a missing folder": {func(t *testing.T, l codexLink) { must(t, os.RemoveAll(l.folder)) }, true},
		"no socket":                  {func(t *testing.T, l codexLink) { must(t, os.Remove(l.link)) }, true},
		"another link":               {func(t *testing.T, l codexLink) { relink(t, l.link, l.temporary+"/elsewhere") }, false},
		"a file for a socket": {func(t *testing.T, l codexLink) {
			must(t, errors.Join(os.Remove(l.link), os.WriteFile(l.link, nil, 0o600)))
		}, false},
		"a refused connection": {func(t *testing.T, l codexLink) {
			must(t, os.Remove(l.target))
			listener, err := net.ListenUnix("unix", &net.UnixAddr{
				Name: l.target,
				Net:  "unix",
			})
			must(t, err)
			listener.SetUnlinkOnClose(false)
			must(t, errors.Join(listener.Close(), os.Chmod(l.target, 0o700)))
		}, true},
	} {
		t.Run(name, func(t *testing.T) {
			l := linked(t, standSocket(t))
			sockets := SocketsOf(uint32(os.Getuid()))
			sockets.temporary = l.temporary
			tc.change(t, l)
			if got := sockets.Silent(context.Background(), l.link, time.Second); got != tc.want {
				t.Error(got)
			}
		})
	}
}
