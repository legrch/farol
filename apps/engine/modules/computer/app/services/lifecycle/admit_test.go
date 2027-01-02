//go:build darwin || linux

package lifecycle

import (
	"errors"
	"strings"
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
	if err := m.AdmitMember(ctx, AdmitMemberCommand{Digest: b}); !errors.Is(err, domain.ErrLifecyclePrepared) {
		t.Fatal(err)
	}
	for _, want := range []error{nil, domain.ErrLifecycleJoined} {
		if err := m.AdmitMember(ctx, AdmitMemberCommand{Digest: a}); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	for _, want := range []error{nil, domain.ErrLifecycleUnjoined} {
		if err := depart(m.Service); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	if err := m.AdmitMember(ctx, AdmitMemberCommand{Digest: a}); !errors.Is(err, domain.ErrLifecycleJoined) {
		t.Fatal(err)
	}
}
