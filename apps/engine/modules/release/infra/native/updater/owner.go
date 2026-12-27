package updater

import (
	"os"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"golang.org/x/sys/unix"
)

// OwnedCustody is only for the explicit closed entry point whose initiator
// already holds both the promotion lease and the installation directory.
// Legacy closed and live entry points never inspect descriptor 9.
type OwnedCustody struct{ Custody }

const installationFD = 9

type ownedInput struct {
	client.UpdaterInput
	slot *os.File
}

func (i ownedInput) Close() error { return join(false, i.UpdaterInput.Close(), i.slot.Close()) }

type ownedLease struct {
	lease
	slot *os.File
}

func (c OwnedCustody) TakeClosed() (client.UpdaterInput, client.UpdaterChannels, client.UpdaterLease, error) {
	// Only an inherited directory is accepted. Do not wrap a descriptor reused
	// by the runtime when the launcher failed to supply the slot.
	var st unix.Stat_t
	flags, e := unix.FcntlInt(installationFD, unix.F_GETFD, 0)
	if e != nil || flags&unix.FD_CLOEXEC != 0 || unix.Fstat(installationFD, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || setCloseOnExec(installationFD) != nil {
		// Transfer the request, ACK and continuation to the common close
		// path even on refusal. No request byte is read and fd5 is borrowed.
		input, channels, held, err := c.Custody.TakeClosed()
		return input, channels, held, join(false, fail(false), err)
	}
	slot := os.NewFile(installationFD, "farol-inherited-applications")
	input, channels, held, err := c.Custody.TakeClosed()
	l, ok := held.(lease)
	if err != nil || !ok || input == nil || channels == nil {
		return input, channels, nil, join(false, fail(false), err, slot.Close())
	}
	return ownedInput{input, slot}, channels, ownedLease{l, slot}, nil
}

func (c OwnedCustody) AdmitClosed(borrowed client.UpdaterFiles, l client.UpdaterLease, r release.HelperRequest, expected []byte, until time.Time) (client.UpdaterAdmission, error) {
	f, err := files(borrowed)
	held, ok := l.(ownedLease)
	if err != nil || !ok || held.slot == nil {
		return nil, fail(false)
	}
	a, err := newClosedAdmission(f, held.file, r, expected, until)
	if err != nil {
		return nil, err
	}
	a.transferred = held.slot
	return a, nil
}
