package owner

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type root struct {
	name string
}

type testClock struct{}

func (testClock) Now() time.Time {
	return time.Unix(1, 0)
}

// inputs is one complete root, its claim set and the write owners.
type inputs struct {
	mutationcap.Deps
	Claim  capabilityport.Operations
	Claims capabilityport.Claims
	IDs    clientport.IDs
}

func (d inputs) owner() Deps {
	return Deps{
		Root:   d.Deps,
		Claim:  d.Claim,
		Claims: d.Claims,
		IDs:    d.IDs,
	}
}

func complete(t *testing.T) inputs {
	t.Helper()
	claims, err := claimcap.New(claimcap.Deps{
		Gate:    &sync.Mutex{},
		Revoked: unknownStub(func() bool { return false }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return inputs{
		Deps: mutationcap.Deps{
			Gate: gateStub(func() gate.Gate { return &sync.Mutex{} }),
			ID:   mutationcap.RootOf(&root{"root"}),
			Identity: identityStub(func() authority.PublicationIdentity {
				return authority.PublicationIdentity{
					ProfileID:  "00000000-0000-4000-8000-000000000001",
					OwnerID:    "owner",
					ComputerID: "00000000-0000-4000-8000-000000000002",
				}
			}),
			Renew: renewStub(func(context.Context) error { return nil }),
			Authority: authorityStub(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
				return nil, nil
			}),
			Clock:    clockStub(func() clock.Clock { return nil }),
			Fallback: testClock{},
			Writes: capabilityport.MutationOwners{
				Repository: struct {
					repoport.MutationJournal
				}{},
				Native: struct {
					clientport.MutableWorkspace
				}{},
				Digester: struct {
					clientport.MutationDigester
				}{},
			},
		},
		Claim:  consumeStub(func(string) error { return nil }),
		Claims: claims,
		IDs:    freshIDs(func() (string, error) { return "id", nil }),
	}
}

func composed(t *testing.T) *Capability {
	t.Helper()
	d := complete(t)
	o, err := New(d.owner())
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestNewNeedsACompleteRootAClaimAndItsSet(t *testing.T) {
	for name, edit := range map[string]func(*inputs){
		"root": func(d *inputs) { d.ID = mutationcap.RootID{} },
		"gate": func(d *inputs) { d.Gate = nil },

		"new ID": func(d *inputs) { d.IDs = nil },
		"clock":  func(d *inputs) { d.Clock = nil },
		"profile": func(d *inputs) {
			d.Identity = identityStub(func() authority.PublicationIdentity { return authority.PublicationIdentity{} })
		},
		"digester":  func(d *inputs) { d.Writes.Digester = nil },
		"claim set": func(d *inputs) { d.Claims = nil },
		"claim":     func(d *inputs) { d.Claim = nil },
	} {
		d := complete(t)
		edit(&d)
		if o, err := New(d.owner()); o != nil || !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Error(name, o, err)
		}
	}
	o := composed(t)
	if o.Capability == nil || !o.Ready() {
		t.Fatal("a complete root composed no ledger")
	}
	o.Writes.Digester = nil
	if o.Ready() {
		t.Fatal("the ledger did not read the write owners it holds now")
	}
}

type freshIDs func() (string, error)

func (f freshIDs) NewID() (string, error) {
	return f()
}

type consumeStub func(id string) error

func (f consumeStub) Consume(id string) error {
	return f(id)
}

type gateStub func() gate.Gate

func (f gateStub) NewGate() gate.Gate {
	return f()
}

type identityStub func() authority.PublicationIdentity

func (f identityStub) PublicationIdentity() authority.PublicationIdentity {
	return f()
}

type clockStub func() clock.Clock

func (f clockStub) CurrentClock() clock.Clock {
	return f()
}

type renewStub func(ctx context.Context) error

func (f renewStub) Refresh(ctx context.Context) error {
	return f(ctx)
}

type authorityStub func(ctx context.Context, v identity.Publication) (capabilityport.CurrentOwnerApproval, error)

func (f authorityStub) Approval(ctx context.Context, v identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
	return f(ctx, v)
}

type unknownStub func() bool

func (f unknownStub) Unknown() bool {
	return f()
}
