//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// An ended connection gives the lifetime up, and one that did not leave keeps
// its marker as history.
func TestAnEndedConnectionIsNoMember(t *testing.T) {
	end(t, connected(t).Service)
	m := joined(t)
	stop(t, m.owner)
	if err := confirm(t, m.owner, 20*time.Millisecond); !errors.Is(err, domain.ErrLifecycleMember) {
		t.Fatal(err)
	}
	end(t, m.Service)
	if err := confirm(t, m.owner, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	entries, err := m.files.ListMarkers()
	if err != nil {
		t.Fatal(err)
	}
	if members, err := lifecycle.Members(entries); err != nil || len(members) != 1 {
		t.Fatal(members, err)
	}
	if err := m.Serve(ctx, Recording, false, nil); !errors.Is(err, domain.ErrLifecycleUnjoined) {
		t.Fatal(err)
	}
}

// confirm confirms the newest Stop; wait, where set, bounds the wait for the
// members.
func confirm(t *testing.T, s *lifecyclecap.Capability, wait time.Duration) error {
	t.Helper()
	bounded := ctx
	if wait > 0 {
		var cancel context.CancelFunc
		bounded, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	return s.ConfirmStop(bounded, current(t, s))
}
