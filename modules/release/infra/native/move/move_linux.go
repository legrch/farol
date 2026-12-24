//go:build linux && farol_linux_desk

package move

import (
	"github.com/legrch/farol/pkg/trace"
	"golang.org/x/sys/unix"
)

// deskBackend is renameat2 over a disposable tree, with a step on each side of
// every move and after every directory sync.
type deskBackend struct{ unixBackend }

func (b deskBackend) move(l int, ln string, r int, rn string, exchange bool) error {
	verb := "rename"
	if exchange {
		verb = "exchange"
	}
	trace.Step(verb + "-before")
	err := b.unixBackend.move(l, ln, r, rn, exchange)
	trace.Step(verb + "-after")
	return err
}

func (b deskBackend) sync(fd int) error {
	err := b.unixBackend.sync(fd)
	trace.Step("move-sync-after")
	return err
}

func productionBackend() backend {
	return deskBackend{unixBackend{effect: func(l int, ln string, r int, rn string, exchange bool) error {
		flags := uint(unix.RENAME_NOREPLACE)
		if exchange {
			flags = unix.RENAME_EXCHANGE
		}
		return unix.Renameat2(l, ln, r, rn, flags)
	}}}
}
