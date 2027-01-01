//go:build darwin || linux

package lifecycle

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

var b = strings.Repeat("b", 64)

func TestAConnectionIsAMemberOnce(t *testing.T) {
	m := connected(t)
	if err := depart(m.Service); !errors.Is(err, domain.ErrLifecycleUnjoined) {
		t.Fatal(err)
	}
	// A refused join leaves it free to join.
	if _, err := m.Admit(ctx, AdmitCommand{Digest: b}); !errors.Is(err, domain.ErrLifecyclePrepared) {
		t.Fatal(err)
	}
	for _, want := range []error{nil, domain.ErrLifecycleJoined} {
		if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	for _, want := range []error{nil, domain.ErrLifecycleUnjoined} {
		if err := depart(m.Service); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrLifecycleJoined) {
		t.Fatal(err)
	}
}

func TestALaunchWithoutARootAdmitsNobody(t *testing.T) {
	c := New(Deps{Gate: &sync.Mutex{}})
	if _, err := c.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrLifecycleAbsent) {
		t.Fatal(err)
	}
	if err := (membership{Service: c}).Serve(ctx, working, false, nil); !errors.Is(err, domain.ErrLifecycleUnjoined) {
		t.Fatal(err)
	}
	if _, err := c.Watch(ctx, WatchQuery{}); !errors.Is(err, domain.ErrLifecycleUnjoined) {
		t.Fatal(err)
	}
	end(t, c)
}
