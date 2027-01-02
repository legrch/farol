package disk

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
	"github.com/legrch/farol/tests/support/closeprobe"
)

func assertConsumed(t *testing.T, d *Disk, p *closeprobe.Probe, count int) {
	t.Helper()
	if d.dir != -1 || d.lock != -1 || len(p.FDs) != count {
		t.Fatal("did not consume each owned descriptor exactly once")
	}
	first := d.Close()
	if again := d.Close(); again != first || len(p.FDs) != count {
		t.Fatal("close retried an owner or changed its receipt")
	}
}

func TestCloseLostReceiptIsStickyAndDoesNotRecloseReusedFD(t *testing.T) {
	held, err := Open(context.Background(), closeprobe.PrivateRoot(t), Native())
	if err != nil {
		t.Fatal("control owner did not open")
	}
	home := t.TempDir()
	p := closeprobe.New(t)
	lock, dir := held.lock, held.dir
	lockCause, dirCause := &closeprobe.Receipt{Owner: "lock"}, &closeprobe.Receipt{Owner: "directory"}
	p.FDCauses = []error{lockCause, dirCause}
	var borrowed *os.File
	p.AfterFD = func(int) {
		if borrowed == nil {
			var err error
			borrowed, err = os.CreateTemp(home, "borrowed-after-close-")
			if err != nil {
				t.Fatal("borrowed handle setup failed")
			}
		}
	}
	held.operations.CloseFD, held.operations.CloseFile = p.CloseFD, p.CloseFile
	first := held.Close()
	if fault.OutcomeUnknown(first) || !errors.Is(first, lockCause) || !errors.Is(first, dirCause) {
		t.Fatal("Close discarded an original owned-handle receipt")
	}
	closeprobe.SafeStoreError(t, first)
	if len(p.FDs) != 2 || p.FDs[0] != lock || p.FDs[1] != dir {
		t.Fatal("Close touched a different handle or skipped a remaining owner")
	}
	for range 3 {
		if held.Close() != first {
			t.Fatal("repeated Close falsely claimed success")
		}
	}
	assertConsumed(t, held, p, 2)
	if _, err := borrowed.Write([]byte("foreign owner remains live")); err != nil {
		t.Fatal("repeated Close touched the new owner")
	}
	if err := borrowed.Close(); err != nil {
		t.Fatal("borrowed owner cleanup failed")
	}
}
