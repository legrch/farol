//go:build darwin || linux

package fence

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// A refused admission that could not be given up is told as that, and keeps why
// it was refused.
func TestARefusedAdmissionThatStaysHeldIsUnknown(t *testing.T) {
	s, repo, _ := fixture(t)
	if _, err := s.Raise(ctx, RaiseCommand{Operation: domain.Operation{ID: "summary", Task: "task"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Acquire(ctx, AcquireCommand{}); !errors.Is(err, domain.ErrActive) || errors.Is(err, domain.ErrRelease) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
	repo.admission = errDisk
	if _, err := s.Acquire(ctx, AcquireCommand{}); !errors.Is(err, domain.ErrRelease) || !errors.Is(err, domain.ErrActive) || !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}
