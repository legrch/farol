package codex

import (
	"context"
	"errors"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestProfileClientsHandOutTheOriginalClientOrNone(t *testing.T) {
	original, _ := newFixture(t)
	s := testSelection()
	sealed := selectionclient.ProfileSelection{
		Selection: s,
		Followup:  authorityFollowup(s),
		Interrupt: authorityInterrupt(s),
	}
	uncertain := errors.New("construction uncertain")
	for name, c := range map[string]struct {
		c   *Client
		err error
	}{
		"client":            {original, nil},
		"client-with-error": {original, uncertain},
		"refused":           {nil, uncertain},
		"absent":            {nil, nil},
	} {
		clients := &ProfileClients{New: func(got selectionclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*Client, error) {
			if got != sealed || grant == nil || dispatch == nil {
				t.Fatal(name, "sealed selection or grants replaced")
			}
			return c.c, c.err
		}}
		handle, err := clients.Open(clientport.OpenParams{
			Selection: sealed,
			Grant:     func(context.Context, task.Binding) error { return nil },
			Dispatch:  fixtureDispatchCheck,
		})
		if original, _ := handle.(*Client); err != c.err || (handle == nil) != (c.c == nil) || original != c.c {
			t.Fatal(name, handle, err)
		}
	}
	// The native constructor refuses an invalid selection before any effect.
	if handle, err := NewNative().Clients.Open(clientport.OpenParams{
		Selection: selectionclient.ProfileSelection{},
		Grant:     nil,
		Dispatch:  nil,
	}); handle != nil || !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(handle, err)
	}
}

// The native constructor is inert, so what it was given can be read back without
// a host.
func TestNativeClientsCarryOnlyTheGrantedInterrupt(t *testing.T) {
	s := testSelection()
	allow := func(context.Context, task.Binding) error { return nil }
	for name, q := range map[string]selectionclient.InterruptQualification{
		"granted": authorityInterrupt(s),
		"absent":  {},
	} {
		sealed := selectionclient.ProfileSelection{
			Selection: s,
			Interrupt: q,
		}
		handle, err := NewNative().Clients.Open(clientport.OpenParams{
			Selection: sealed,
			Grant:     allow,
			Dispatch:  fixtureDispatchCheck,
		})
		if err != nil || handle.(*Client).interrupt != q {
			t.Fatal(name, "native client lost or invented the grant", err)
		}
		if err := handle.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	crossed := authorityInterrupt(s)
	crossed.Selection.SocketPath = "/other/socket"
	if handle, err := NewNative().Clients.Open(clientport.OpenParams{
		Selection: selectionclient.ProfileSelection{
			Selection: s,
			Interrupt: crossed,
		},
		Grant:    allow,
		Dispatch: fixtureDispatchCheck,
	}); handle != nil || !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("unbound grant built a client", err)
	}
}
