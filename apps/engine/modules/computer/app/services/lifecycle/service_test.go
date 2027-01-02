package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestANewMembershipHasNothingToLeave(t *testing.T) {
	membership := New(Deps{Gate: &sync.Mutex{}})
	err := membership.DepartMember(context.Background(), DepartMemberCommand{})
	if !errors.Is(err, domain.ErrLifecycleUnjoined) {
		t.Fatal(err)
	}
}
