//go:build darwin || linux

package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestPrepareOutcomes(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, "x"); !errors.Is(err, domain.ErrLifecycleDigest) {
		t.Fatal(err)
	}
	repo.sync = errDisk
	if err := prepare(s, a); !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	repo.sync, repo.release = nil, errDisk
	if err := prepare(s, b); !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	// Nothing to revoke and nothing written: a plain refusal.
	s, _, root := fixture(t)
	shells := filepath.Join(root, "execution-fence")
	if err := errors.Join(os.Mkdir(shells, 0o700), os.WriteFile(filepath.Join(shells, "shell-x"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := prepare(s, a); !errors.Is(err, domain.ErrLifecycleShell) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}

// The Stop lands after the preparation removed the old marker.
func TestAStopDuringAPublicationRevokesWhatItPublished(t *testing.T) {
	s, repo, _ := fixture(t)
	repo.marking = func(name string) {
		if name == lifecycle.Prepared(a) {
			stop(t, s)
		}
	}
	err := prepare(s, a)
	if !errors.Is(err, domain.ErrLifecycleStopped) {
		t.Fatal(err)
	}
	if failure.Of(err) != failure.Unknown {
		t.Fatal("something was written", err)
	}
	if revoked, err := repo.HasMarker(lifecycle.Revoked(a)); !revoked || err != nil {
		t.Fatal(revoked, err)
	}
	if got := observe(t, s); !got.Stopping || !got.Unconfirmed {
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
			if !errors.Is(err, domain.ErrLifecycleStopped) || failure.Of(err) != failure.Refused {
				t.Fatal(err)
			}
			for _, marker := range []string{lifecycle.Prepared(b), lifecycle.Revoked(a)} {
				if there, err := repo.HasMarker(marker); there || err != nil {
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
	if err := s.ConfirmStop(ctx, asked); !errors.Is(err, domain.ErrLifecycleStop) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	if there, err := repo.HasMarker(lifecycle.Revoked(a)); there || err != nil {
		t.Fatal("an overtaken confirmation revoked", err)
	}
}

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
	if err := s.Leave(ctx, capabilityport.LeaveParams{
		Member:            member,
		EffectsUnresolved: false,
	}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, domain.ErrLifecycleStopped) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
	for _, digest := range []string{a, b} {
		if _, err := s.Join(ctx, digest); err == nil {
			t.Fatal("joined", digest)
		}
	}
}
