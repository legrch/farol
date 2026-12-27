package updater

import (
	"context"
	"os"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/channel"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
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

var _ client.OwnedExchange = OwnedSender{}

// OwnedSender performs one exchange while lending the caller's two owners.
// Start must synchronously transfer the borrowed descriptors to one trusted child
// and return its measured identity. Defer both original closes even on failure.
// The callback context bounds startup only. The process must have a separate
// lifetime: cancellation after a successful exchange must not kill it.
// StartOwned closes the originals before continuation on the success path.
type OwnedSender struct {
	Promotion *lock.Lease
	Slot      *lock.Slot
	Start     func(context.Context, []*os.File) (release.HelperSelfIdentity, error)
}

func (s OwnedSender) Exchange(ctx context.Context, request []byte, expected release.HelperIdentity,
	inspect func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error,
	confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) (result error) {
	if ctx == nil || s.Promotion == nil || s.Slot == nil || s.Start == nil || inspect == nil || before == nil || confirm == nil {
		return fail(false)
	}
	parent, err := channel.NewParent()
	if err != nil {
		return fail(false, err)
	}
	started := false
	defer func() { result = join(started, result, parent.Close()) }()
	var identity release.HelperSelfIdentity
	err = lock.StartOwned(ctx, s.Promotion, s.Slot, lock.Identity(expected),
		func(active context.Context, promotion, slot *os.File) ([]byte, error) {
			if err := inspect(active); err != nil {
				return nil, err
			}
			return parent.Exchange(active, request, func(req, ack, continuation *os.File) error {
				started = true
				var err error
				identity, err = s.Start(active, []*os.File{req, ack, promotion, continuation, nil, nil, slot})
				if err != nil {
					return err
				}
				if identity.PID <= 1 || identity.ProcessStart == "" {
					return fail(true)
				}
				return active.Err()
			}, func() error { return before(active, identity) })
		},
		func(active context.Context, ack []byte) ([]byte, error) { return confirm(active, identity, ack) },
		func(active context.Context, frame []byte) error { return parent.Continue(active, frame) },
	)
	return join(started, err)
}
