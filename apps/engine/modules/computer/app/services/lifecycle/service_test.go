//go:build darwin || linux

package lifecycle

import (
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestALaunchWithoutARootAdmitsNobody(t *testing.T) {
	c := New(Deps{Gate: &sync.Mutex{}})
	if err := c.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrLifecycleAbsent) {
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
