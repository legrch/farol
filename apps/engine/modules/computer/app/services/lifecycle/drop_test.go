//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type noIdentity struct{ repo.Lifecycle }

// A member lives by its lock and by nothing its marker says: one whose marker is
// cut short is not overlooked.
func TestACutMemberMarkerHidesNoLivingMember(t *testing.T) {
	s, _, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	member := join(t, s, a)
	if err := os.Truncate(filepath.Join(root, domain.Directory, member.marker), 0); err != nil {
		t.Fatal(err)
	}
	next, _, _ := at(t, root)
	if _, err := next.Fresh(ctx, FreshCommand{Patience: 50 * time.Millisecond, Admit: func(context.Context) error {
		t.Error("admitted beside a living member")
		return nil
	}}); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	stop(t, s)
	if err := confirm(s, 50*time.Millisecond); !errors.Is(err, domain.ErrMember) {
		t.Fatal(err)
	}
	if _, err := s.Drop(ctx, DropCommand{Member: member}); err != nil {
		t.Fatal(err)
	}
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
}
