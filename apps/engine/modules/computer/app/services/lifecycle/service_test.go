//go:build darwin || linux

package lifecycle

import (
	"errors"
	"io/fs"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func (f *faults) Marker(name string) (bool, error) {
	held, err := f.Repo.Marker(name)
	if hook := f.marked; hook != nil {
		f.marked = nil
		hook()
	}
	return held, err
}

// The Stop lands after the preparation removed the old marker.
func TestAStopDuringAPublicationRevokesWhatItPublished(t *testing.T) {
	s, repo, _ := fixture(t)
	repo.marking = func(name string) {
		if name == domain.Prepared(a) {
			stop(t, s)
		}
	}
	err := prepare(s, a)
	if !errors.Is(err, domain.ErrStopped) {
		t.Fatal(err)
	}
	if failure.Of(err) != failure.Unknown {
		t.Fatal("something was written", err)
	}
	if revoked, err := repo.Marker(domain.Revoked(a)); !revoked || err != nil {
		t.Fatal(revoked, err)
	}
	if got := observe(t, s); !got.Stopping || !got.Unconfirmed {
		t.Fatal(got)
	}
}

func TestNewNeedsAnIdentity(t *testing.T) {
	if _, err := New(noIdentity{}, nil); !errors.Is(err, fs.ErrPermission) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}
