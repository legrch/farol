package stage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/pkg/profile"
)

// qualifiedFixture is a real retained profile on a disposable empty root.
// No publication, process, installed profile or live connector is involved.
func qualifiedFixture(t *testing.T) (*profile.Qualified, string) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Requires native profile qualification")
	}
	parent, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "..", "_output", "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "stage-owner-")
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last first: the qualified profile registered below closes
	// before the root goes. No test here leaves an unknown native effect
	// to preserve, so the root goes on failure as well.
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
	for _, name := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	q, err := profile.Qualify(profile.Binding{ProfileID: "stage-test", Root: root, Device: uint64(stat.Dev), Inode: stat.Ino})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { q.Close() })
	return q, root
}

func code(err error) profile.Code {
	var failure *profile.Failure
	if errors.As(err, &failure) {
		return failure.Code
	}
	return ""
}

func TestNewRefusesAMissingProfile(t *testing.T) {
	o, err := New(nil)
	if o != nil || code(err) != profile.Unavailable {
		t.Fatal("missing profile admitted", o, err)
	}
}

func TestOwnerRefusesWhatItCannotLend(t *testing.T) {
	used := false
	use := func(context.Context, int, port.Root) error { used = true; return nil }
	var nilOwner *Owner
	if err := nilOwner.Run(context.Background(), use); code(err) != profile.Unavailable {
		t.Fatal("nil owner lent", err)
	}
	if err := nilOwner.Close(); err != nil {
		t.Fatal(err)
	}
	// An owner with no retained profile has no release and lends nothing.
	if err := (&Owner{}).Run(context.Background(), use); code(err) != profile.Unavailable || used {
		t.Fatal("empty owner lent", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (&Owner{release: func(int) error { return nil }}).Run(cancelled, use); code(err) != profile.Unavailable || used {
		t.Fatal("cancelled context lent", err)
	}
	if err := (&Owner{release: func(int) error { return nil }}).Run(context.Background(), nil); code(err) != profile.Unavailable {
		t.Fatal("nil callback lent", err)
	}
}

// A qualified owner refuses a nil use before it borrows the descriptor,
// and still lends it afterwards.
func TestQualifiedOwnerRefusesANilUseBeforeBorrowing(t *testing.T) {
	q, _ := qualifiedFixture(t)
	o, err := New(q)
	if err != nil {
		t.Fatal(err)
	}
	borrowed := false
	o.release = func(fd int) error {
		borrowed = true
		return closeDescriptor(fd)
	}
	if err := o.Run(context.Background(), nil); code(err) != profile.Unavailable || borrowed {
		t.Fatal("nil callback lent", err, borrowed)
	}
	used := false
	if err := o.Run(context.Background(), func(context.Context, int, port.Root) error { used = true; return nil }); err != nil || !used || !borrowed {
		t.Fatal("the owner stopped lending after a nil callback", err, used, borrowed)
	}
	if err := o.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerLendsTheOriginalDescriptorAndCloseJoinsIt(t *testing.T) {
	q, _ := qualifiedFixture(t)
	o, err := New(q)
	if err != nil {
		t.Fatal(err)
	}
	computer, _, err := q.Roots()
	if err != nil {
		t.Fatal(err)
	}
	entered, release, returned := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		returned <- o.Run(context.Background(), func(_ context.Context, fd int, selected port.Root) error {
			var actual unix.Stat_t
			if err := unix.Fstat(fd, &actual); err != nil {
				return err
			}
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err != nil || flags&unix.FD_CLOEXEC == 0 {
				return profile.Fail(profile.Refused)
			}
			if strconv.FormatUint(uint64(actual.Dev), 10) != selected.Device || strconv.FormatUint(actual.Ino, 10) != selected.Inode ||
				selected.Device != strconv.FormatUint(computer.Device, 10) || selected.Inode != strconv.FormatUint(computer.Inode, 10) ||
				selected.Path != computer.Path {
				return profile.Fail(profile.Refused)
			}
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("attempt did not enter")
	}
	calledConcurrent := false
	if err := o.run(context.Background(), func(context.Context, int, profile.Root) error { calledConcurrent = true; return nil }); err == nil || calledConcurrent {
		t.Fatal("concurrent attempt admitted")
	}
	closed, closedAgain := make(chan error, 1), make(chan error, 1)
	go func() { closed <- o.Close() }()
	go func() { closedAgain <- o.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for !FixtureClosing(o) {
		if time.Now().After(deadline) {
			t.Fatal("close did not begin")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-closed:
		t.Fatal("closed before callback returned", err)
	case err := <-closedAgain:
		t.Fatal("closed before callback returned", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-returned; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if err := <-closedAgain; err != nil {
		t.Fatal(err)
	}
	called := false
	if err := o.run(context.Background(), func(context.Context, int, profile.Root) error { called = true; return nil }); code(err) != profile.Unavailable || called {
		t.Fatal("closed owner admitted attempt", err)
	}
}

func TestOwnerReportsAnUnconfirmedDescriptorCloseAndStops(t *testing.T) {
	q, _ := qualifiedFixture(t)
	o, err := New(q)
	if err != nil {
		t.Fatal(err)
	}
	o.release = func(fd int) error {
		if err := closeDescriptor(fd); err != nil {
			return err
		}
		return profile.Fail(profile.CleanupUnknown) // Closed fixture fd; inject lost close acknowledgement.
	}
	if err := o.run(context.Background(), func(context.Context, int, profile.Root) error { return nil }); code(err) != profile.CleanupUnknown {
		t.Fatal("close failure hidden", err)
	}
	called := false
	if err := o.run(context.Background(), func(context.Context, int, profile.Root) error { called = true; return nil }); err == nil || called {
		t.Fatal("uncertain cleanup admitted another attempt")
	}
	if err := o.Close(); code(err) != profile.CleanupUnknown {
		t.Fatal("cleanup uncertainty was lost", err)
	}
}

func TestOwnerShowsAProfileThatDriftedAndRefusesAReplacedOne(t *testing.T) {
	q, root := qualifiedFixture(t)
	second, err := New(q)
	if err != nil {
		t.Fatal(err)
	}
	drift, err := New(q)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "computer")
	called := false
	err = drift.run(context.Background(), func(context.Context, int, profile.Root) error {
		called = true
		if err := os.Rename(state, state+"-old"); err != nil {
			return err
		}
		return os.Mkdir(state, 0700)
	})
	if err == nil || !called {
		t.Fatal("profile drift after callback was hidden")
	}
	if err := drift.Close(); err != nil {
		t.Fatal(err)
	}
	called = false
	if err := second.run(context.Background(), func(context.Context, int, profile.Root) error { called = true; return nil }); err == nil || called {
		t.Fatal("replaced qualified state admitted")
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}
