package updater

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// The lease flag change adds FD_CLOEXEC and nothing else, and is idempotent.
func TestClosedHelperSetCloseOnExecAddsOnlyThatBit(t *testing.T) {
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[0])
	defer unix.Close(fds[1])
	fd := uintptr(fds[0])
	if _, err := unix.FcntlInt(fd, unix.F_SETFD, 0); err != nil {
		t.Fatal(err)
	}
	statusBefore, err := unix.FcntlInt(fd, unix.F_GETFL, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := setCloseOnExec(fd); err != nil {
			t.Fatal(err)
		}
		flags, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
		if err != nil || flags != unix.FD_CLOEXEC {
			t.Fatalf("F_GETFD = %#x, %v", flags, err)
		}
		if st, err := unix.FcntlInt(fd, unix.F_GETFL, 0); err != nil || st != statusBefore {
			t.Fatalf("F_GETFL changed: %#x -> %#x, %v", statusBefore, st, err)
		}
	}
	if err := setCloseOnExec(^uintptr(0)); err == nil {
		t.Fatal("invalid descriptor accepted")
	}
}

func TestClosedHelperLeaseCloseOnExecRefusesWrongDescriptorUnchanged(t *testing.T) {
	if err := leaseCloseOnExec(nil); err == nil {
		t.Fatal("nil lease was accepted")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if r.Fd() == 5 {
		t.Skip("pipe landed on fd5")
	}
	if _, err := unix.FcntlInt(r.Fd(), unix.F_SETFD, 0); err != nil {
		t.Fatal(err)
	}
	if err := leaseCloseOnExec(r); err == nil {
		t.Fatal("a descriptor other than fd5 was accepted as the lease")
	}
	if flags, err := unix.FcntlInt(r.Fd(), unix.F_GETFD, 0); err != nil || flags != 0 {
		t.Fatalf("refused descriptor flags changed: %d %v", flags, err)
	}
}

func TestLiveHelperTakeRefusesNilAndAliasedRoles(t *testing.T) {
	if _, _, err := takeLive(liveFiles{}); err == nil {
		t.Fatal("nil roles accepted")
	}
	file, err := os.CreateTemp(t.TempDir(), "role")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, _, err = takeLive(liveFiles{Request: file, ACK: file}); err == nil {
		t.Fatal("aliased roles accepted")
	}
}

// A closed take refuses absent and aliased roles before any request IO, and
// closes every consumed transport.
func TestTakeClosedRefusesNilAndAliasedRoles(t *testing.T) {
	if input, channels, err := takeClosed(closedFiles{}); err == nil || input != nil || channels != nil {
		t.Fatal("nil roles accepted")
	}
	file, err := os.CreateTemp(t.TempDir(), "role")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, _, err = takeClosed(closedFiles{Request: file, ACK: file, Lease: file, Continuation: file}); err == nil {
		t.Fatal("aliased roles accepted")
	}
}

// The lease is borrowed only as fd5 with close-on-exec; anything else refuses
// before the callback.
func TestBorrowLeaseRefusesBeforeTheCallback(t *testing.T) {
	called := false
	fn := func() error { called = true; return nil }
	if err := (lease{}).Borrow(fn); err == nil {
		t.Fatal("a nil lease was borrowed")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if r.Fd() == leaseFD {
		t.Skip("pipe landed on fd5")
	}
	if err := (lease{r}).Borrow(fn); err == nil || called {
		t.Fatal("a descriptor other than fd5 was borrowed", err, called)
	}
}
