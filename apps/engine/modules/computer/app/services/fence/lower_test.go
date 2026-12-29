//go:build darwin || linux

package fence

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// One operation lowering its fence leaves every other one up.
func TestAFenceIsLoweredOnlyByItsOwnOperation(t *testing.T) {
	s, repo, _ := fixture(t)
	for _, id := range []string{"1", "2"} {
		if err := raise(s, id, "task"+id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Release(ctx, ReleaseCommand{TaskID: "task1"}); err != nil {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrActive) {
		t.Fatal("the other fence fell", err)
	}
	repo.sync = errDisk
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "2"}); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}
