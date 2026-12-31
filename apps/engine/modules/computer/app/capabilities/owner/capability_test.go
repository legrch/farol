package owner

import (
	"context"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/port/gate"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type root struct{ name string }

type clock struct{}

func (clock) Now() time.Time { return time.Unix(1, 0) }

// inputs is one complete root, its claim set and the write owners.
type inputs struct {
	mutationcap.Dependencies
	Claim  func(string) error
	Claims *claimcap.Capability
	Valid  func(string) bool
	NewID  func() (string, error)
}

func (d inputs) owner() Dependencies {
	return Dependencies{Root: d.Dependencies, Claim: d.Claim, Claims: d.Claims, Valid: d.Valid, NewID: d.NewID}
}

func complete(t *testing.T) inputs {
	t.Helper()
	claims, err := claimcap.New(claimcap.Dependencies{Gate: &sync.Mutex{}, Revoked: func() bool { return false },
		Valid: func(string) bool { return true }, Unavailable: workspacedomain.Unavailable})
	if err != nil {
		t.Fatal(err)
	}
	return inputs{Dependencies: mutationcap.Dependencies{Gate: func() gate.Gate { return &sync.Mutex{} }, ID: mutationcap.RootOf(&root{"root"}),
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "00000000-0000-4000-8000-000000000001", OwnerID: "owner", ComputerID: "00000000-0000-4000-8000-000000000002"}
		},
		Renew: func(context.Context) error { return nil },
		Authority: func(context.Context, connectorwire.Publication) (computercapability.CurrentOwnerApproval, error) {
			return nil, nil
		},
		Clock: func() port.Clock { return nil }, Fallback: clock{},
		Writes: computercapability.MutationOwners{Repository: struct{ computerrepo.MutationJournal }{}, Native: struct{ computerstore.MutableWorkspace }{}, Digester: struct {
			computerclient.MutationDigester
		}{}}},
		Claim: func(string) error { return nil }, Claims: claims,
		Valid: func(id string) bool { return id != "" }, NewID: func() (string, error) { return "id", nil }}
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
		"root":   func(d *inputs) { d.ID = mutationcap.RootID{} },
		"gate":   func(d *inputs) { d.Gate = nil },
		"valid":  func(d *inputs) { d.Valid = nil },
		"new ID": func(d *inputs) { d.NewID = nil },
		"clock":  func(d *inputs) { d.Clock = nil },
		"profile": func(d *inputs) {
			d.Identity = func() authority.PublicationIdentity { return authority.PublicationIdentity{} }
		},
		"digester":  func(d *inputs) { d.Writes.Digester = nil },
		"claim set": func(d *inputs) { d.Claims = nil },
		"claim":     func(d *inputs) { d.Claim = nil },
	} {
		d := complete(t)
		edit(&d)
		if o, err := New(d.owner()); o != nil || !reflect.DeepEqual(err, workspacedomain.Unavailable()) {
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
