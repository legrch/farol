//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"
	"time"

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
	entries, err := m.files.Entries()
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
