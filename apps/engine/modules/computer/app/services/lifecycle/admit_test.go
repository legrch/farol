//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func (o *open) Admit(_ context.Context, giveWay func(error)) (repo.FenceLock, error) {
	if o.admitting != nil {
		o.admitting()
	}
	if o.refusal != nil {
		return nil, o.refusal
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.admitted++
	o.giveWay = giveWay
	return &admitted{open: o}, nil
}

func TestAConnectionIsAMemberOnce(t *testing.T) {
	m := connected(t)
	if err := depart(m.Connection); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
	// A refused join leaves it free to join.
	if _, err := m.Admit(ctx, AdmitCommand{Digest: b}); !errors.Is(err, domain.ErrPrepared) {
		t.Fatal(err)
	}
	for _, want := range []error{nil, domain.ErrJoined} {
		if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	for _, want := range []error{nil, domain.ErrUnjoined} {
		if err := depart(m.Connection); !errors.Is(err, want) {
			t.Fatal(err, want)
		}
	}
	if _, err := m.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrJoined) {
		t.Fatal(err)
	}
}

func TestALaunchWithoutARootAdmitsNobody(t *testing.T) {
	c := Connect(nil, ConnectionDependencies{Gate: &sync.Mutex{}})
	if _, err := c.Admit(ctx, AdmitCommand{Digest: a}); !errors.Is(err, domain.ErrAbsent) {
		t.Fatal(err)
	}
	if _, err := c.Serve(ctx, ServeCommand{}); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
	if _, err := c.Watch(ctx, WatchQuery{}); !errors.Is(err, domain.ErrUnjoined) {
		t.Fatal(err)
	}
	c.End()
}
