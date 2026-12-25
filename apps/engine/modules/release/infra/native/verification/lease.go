//go:build unix

package verification

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/pkg/trace"
)

var errStart = errors.New("the start of a process could not be read")

// writer keeps the lease of one extraction. Every revision is a new file that
// takes the name of the one before, so a reader sees a whole lease or none.
type writer struct {
	root     *os.Root
	lease    lease.Lease
	write    func(*os.File, []byte) (int, error)
	revision int
}

func newWriter(root *os.Root, first lease.Lease, write func(*os.File, []byte) (int, error)) *writer {
	return &writer{root: root, lease: first, write: write}
}

func (w *writer) publish() error {
	data, err := w.lease.Encode()
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%s.%d.tmp", lease.File, w.revision)
	w.revision++
	trace.Step("write lease " + string(w.lease.Step))
	if err := create(w.root, name, 0o600, data, w.write); err != nil {
		return err
	}
	trace.Step("rename lease " + string(w.lease.Step))
	if err := w.root.Rename(name, lease.File); err != nil {
		return errors.Join(err, w.root.Remove(name))
	}
	return nil
}

// revise writes the next revision. The record on disk stays the last one that was
// published whole.
func (w *writer) revise(next lease.Lease) error {
	last := w.lease
	w.lease = next
	if err := w.publish(); err != nil {
		w.lease = last
		return err
	}
	return nil
}

// observe asks the process table once.
func observe(ctx context.Context, pid int64) (client.ProcessObservation, error) {
	if pid != int64(int(pid)) {
		return client.ProcessObservation{}, errStart
	}
	p, err := probe.New(int(pid))
	if err != nil {
		return client.ProcessObservation{}, err
	}
	return p.Observe(ctx, time.Now().Add(3*time.Second))
}

// systemZone is the zone of the machine now, which every new ps prints in. The one
// that Go loaded for this process stays what it was when the machine moves.
func systemZone() ([]byte, error) { return os.ReadFile("/etc/localtime") }

// start is what the lease says of a process that runs now; present is false when
// there is none. The start has no instant when the zone could not be read, or
// changed around the reading.
func (e *Extractions) start(ctx context.Context, pid int64) (child lease.Child, present bool, err error) {
	child.PID = pid
	before, unread := e.zone()
	seen, err := e.observe(ctx, pid)
	switch {
	case err != nil:
		return child, false, err
	case seen.Presence == client.ProcessAbsent:
		return child, false, nil
	case seen.Presence != client.ProcessPresent || !lease.ValidStart(seen.Start):
		return child, false, errStart
	}
	child.Started = &seen.Start
	after, unreadAfter := e.zone()
	if unread != nil || unreadAfter != nil || !bytes.Equal(before, after) {
		return child, true, nil
	}
	if zone, err := time.LoadLocationFromTZData("", after); err == nil {
		if at, ok := lease.Instant(seen.Start, zone); ok {
			child.StartedAt = &at
		}
	}
	return child, true, nil
}
