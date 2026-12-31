//go:build darwin || linux

package fence

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// One operation lowering its fence leaves every other one up.
func TestAFenceIsLoweredOnlyByItsOwnOperation(t *testing.T) {
	s, repo, _ := fixture(t)
	for _, id := range []string{"1", "2"} {
		if err := raise(s, id, "task"+id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Lower(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Lower(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, "task1"); err != nil {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrFenceActive) {
		t.Fatal("the other fence fell", err)
	}
	repo.sync = errDisk
	if err := s.Lower(ctx, "2"); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}
