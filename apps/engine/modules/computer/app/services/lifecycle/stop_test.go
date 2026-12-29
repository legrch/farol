//go:build darwin || linux

package lifecycle

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// process starts another member of the root and returns how to kill it.
func process(t *testing.T, root string, environment ...string) (kill func()) {
	t.Helper()
	child := exec.Command(os.Args[0], "-test.run=^$")
	child.Env = append(append(os.Environ(), "LIFETIME_MEMBER_ROOT="+root), environment...)
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	kill = sync.OnceFunc(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		_ = input.Close()
	})
	t.Cleanup(kill)
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "joined\n" {
		t.Fatal(line, err)
	}
	return kill
}

func TestANewerStopDuringAProofLeavesItUnconfirmed(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.releasing = func(string) { stop(t, s) }
	if err := confirm(s, 0); !errors.Is(err, domain.ErrStop) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

// A Stop that arrives during the wait for the lock, or during the checks under
// it, is found before anything is written.
func TestAStopBeforeTheFirstWriteLeavesNothingWritten(t *testing.T) {
	for name, when := range map[string]func(*faults, func()){
		"during the wait":   func(f *faults, stop func()) { f.locking = stop },
		"during the checks": func(f *faults, stop func()) { f.fenced = stop },
	} {
		t.Run(name, func(t *testing.T) {
			s, repo, _ := fixture(t)
			if err := prepare(s, a); err != nil {
				t.Fatal(err)
			}
			when(repo, func() { stop(t, s) })
			err := prepare(s, b)
			if !errors.Is(err, domain.ErrStopped) || failure.Of(err) != failure.Refused {
				t.Fatal(err)
			}
			for _, marker := range []string{domain.Prepared(b), domain.Revoked(a)} {
				if there, err := repo.Marker(marker); there || err != nil {
					t.Fatal("something was written", marker, err)
				}
			}
		})
	}
	s, repo, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	stop(t, s)
	asked := current(s)
	repo.locking = func() { stop(t, s) }
	if _, err := s.Confirm(ctx, ConfirmCommand{Seen: asked}); !errors.Is(err, domain.ErrStop) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if there, err := repo.Marker(domain.Revoked(a)); there || err != nil {
		t.Fatal("an overtaken confirmation revoked", err)
	}
}
