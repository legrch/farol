//go:build darwin || linux

package lifecycle

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// A Stop that arrives while a preparation waits for a member wins: admission
// stays closed and the new contract is never published.
func TestAStopWinsOverAWaitingPreparation(t *testing.T) {
	s, _, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	member := join(t, s, a)
	done := make(chan error, 1)
	go func() { done <- prepare(s, b) }()
	time.Sleep(60 * time.Millisecond)
	stop(t, s)
	if _, err := s.Leave(ctx, LeaveCommand{Member: member}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, domain.ErrStopped) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
	for _, digest := range []string{a, b} {
		if _, err := s.Join(ctx, JoinCommand{Digest: digest}); err == nil {
			t.Fatal("joined", digest)
		}
	}
}

func TestJoinRefusesBeforeItMarks(t *testing.T) {
	s, repo, _ := fixture(t)
	for digest, want := range map[string]error{"x": domain.ErrDigest, a: domain.ErrPrepared} {
		if _, err := s.Join(ctx, JoinCommand{Digest: digest}); !errors.Is(err, want) || failure.Of(err) != failure.Refused {
			t.Fatal(digest, err)
		}
	}
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	repo.release = errDisk
	if _, err := s.Join(ctx, JoinCommand{Digest: b}); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	entries, err := repo.Entries()
	if err != nil || strings.Contains(strings.Join(entries, " "), "active-") {
		t.Fatal(entries, err)
	}
}

// alone runs the calling test again in a process of its own and reports whether
// this is that process. What full limits is the whole process's: in the one the
// package runs in, the test log and other tests could not write either.
func alone(t *testing.T) bool {
	t.Helper()
	if os.Getenv(onItsOwn) == t.Name() {
		return true
	}
	again := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.v")
	again.Env = append(os.Environ(), onItsOwn+"="+t.Name())
	out, err := again.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: "+t.Name()+" ")) {
		t.Fatalf("%v\n%s", err, out)
	}
	return false
}

// full runs step on a disk that takes no byte of any file: a file can still be
// made, and its write fails. Only a test that runs alone may ask for it.
func full(t *testing.T, step func()) {
	t.Helper()
	if os.Getenv(onItsOwn) != t.Name() {
		t.Fatal("a full disk outside a process of its own")
	}
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 0, Max: was.Max}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
			t.Fatal(err)
		}
	}()
	step()
}

// markersOf are the names under the lifetime, the lock's apart.
func markersOf(t *testing.T, repo *faults) []string {
	t.Helper()
	entries, err := repo.Entries()
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(entries, func(name string) bool { return name == domain.Lock })
}

// A preparation and a join on a full disk publish nothing that would later close
// the start: the same files serve once there is room.
func TestAPreparationAndAJoinOnAFullDiskPublishNothing(t *testing.T) {
	if !alone(t) {
		return
	}
	s, repo, root := fixture(t)
	var err error
	full(t, func() { err = prepare(s, a) })
	if !errors.Is(err, syscall.EFBIG) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if left := markersOf(t, repo); len(left) != 0 {
		t.Fatal("left of a preparation that failed", left)
	}
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	full(t, func() { _, err = s.Join(ctx, JoinCommand{Digest: a}) })
	if !errors.Is(err, syscall.EFBIG) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if left := markersOf(t, repo); !slices.Equal(left, []string{domain.Prepared(a)}) {
		t.Fatal("left of a join that failed", left)
	}
	next, _, _ := at(t, root)
	if err := freshStart(next); err != nil {
		t.Fatal("the start after it", err)
	}

	// Over an earlier contract the revocation is cut short first. It stands.
	s, repo, root = fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	full(t, func() { err = prepare(s, b) })
	if !errors.Is(err, syscall.EFBIG) {
		t.Fatal(err)
	}
	if left := markersOf(t, repo); !slices.Equal(left, []string{domain.Prepared(a), domain.Revoked(a)}) {
		t.Fatal("left of a preparation that failed", left)
	}
	if _, err := s.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrRevoked) {
		t.Fatal("a cut revocation admitted", err)
	}
	next, _, _ = at(t, root)
	if err := errors.Join(freshStart(next), prepare(next, b)); err != nil {
		t.Fatal(err)
	}
	join(t, next, b)
}

// An earlier version wrote a preparation's marker at its own name, so a full
// disk or a kill left one cut short there. It admits nobody: it is revoked as
// the others are, and closes neither a start nor the proof of a Stop.
func TestACutPreparationAnEarlierVersionLeftIsRevoked(t *testing.T) {
	for _, content := range []string{"", "1"} {
		s, repo, root := fixture(t)
		// As it stands there: the lifetime of a contract that was revoked for the
		// next one, whose own marker was never written whole.
		if err := prepare(s, b); err != nil {
			t.Fatal(err)
		}
		for name, held := range map[string]string{domain.Revoked(b): domain.Content, domain.Prepared(a): content} {
			if err := os.WriteFile(filepath.Join(root, domain.Directory, name), []byte(held), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrMarker) {
			t.Fatalf("%q admitted: %v", content, err)
		}
		next, _, _ := at(t, root)
		if err := freshStart(next); err != nil {
			t.Fatalf("%q closes the start: %v", content, err)
		}
		if !slices.Contains(markersOf(t, repo), domain.Revoked(a)) {
			t.Fatal(content, "is not revoked", markersOf(t, repo))
		}
		if _, err := next.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrMarker) {
			t.Fatalf("%q admitted: %v", content, err)
		}
		if err := prepare(next, strings.Repeat("c", 64)); err != nil {
			t.Fatal(content, err)
		}
		stop(t, next)
		if err := confirm(next, 0); err != nil {
			t.Fatal(content, err)
		}
		// Only a beginning of the content is what a writer left.
		if err := os.WriteFile(filepath.Join(root, domain.Directory, domain.Prepared(a)), []byte("2"), 0o600); err != nil {
			t.Fatal(err)
		}
		last, _, _ := at(t, root)
		if err := freshStart(last); !errors.Is(err, domain.ErrMarker) {
			t.Fatal("a foreign preparation was taken", err)
		}
	}
}
