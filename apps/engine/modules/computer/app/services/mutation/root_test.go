package mutation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

type composingRoot struct{ name string }

// completeRoot is one complete root: its identity and the write owners.
func completeRoot() Root {
	return Root{ID: RootOf(&composingRoot{"root"}),
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
		},
		Renew: func(context.Context) error { return nil },
		Authority: func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		},
		Clock: func() port.Clock { return nil }, Fallback: &testClock{time.Unix(1, 0)}, Gate: func() Gate { return nil },
		Writes: capability.MutationOwners{Repository: struct{ repo.MutationJournal }{}, Native: struct{ storeport.MutableWorkspace }{}, Scratch: struct{ storeport.ScratchWorkspace }{}, Digester: struct{ client.MutationDigester }{}}}
}

func named(id string) bool { return id != "" }

func TestRootNeedsAnIdentityEveryFunctionAndEveryWriteOwner(t *testing.T) {
	identity := func(profile, owner, computer string) func(*Root) {
		return func(r *Root) {
			r.Identity = func() authority.PublicationIdentity {
				return authority.PublicationIdentity{ProfileID: profile, OwnerID: owner, ComputerID: computer}
			}
		}
	}
	for name, edit := range map[string]func(*Root){
		"root":       func(r *Root) { r.ID = RootID{} },
		"typed nil":  func(r *Root) { r.ID = RootOf((*composingRoot)(nil)) },
		"identity":   func(r *Root) { r.Identity = nil },
		"renew":      func(r *Root) { r.Renew = nil },
		"authority":  func(r *Root) { r.Authority = nil },
		"clock":      func(r *Root) { r.Clock = nil },
		"fallback":   func(r *Root) { r.Fallback = nil },
		"gate":       func(r *Root) { r.Gate = nil },
		"profile":    identity("", "owner", "computer"),
		"owner":      identity("profile", "", "computer"),
		"computer":   identity("profile", "owner", ""),
		"repository": func(r *Root) { r.Writes.Repository = nil },
		"native":     func(r *Root) { r.Writes.Native = nil },
		"scratch":    func(r *Root) { r.Writes.Scratch = nil },
		"digester":   func(r *Root) { r.Writes.Digester = nil },
	} {
		r := completeRoot()
		edit(&r)
		if err := r.Complete(named); err == nil {
			t.Error(name)
		}
	}
	r := completeRoot()
	if err := r.Complete(named); err != nil || !r.Ready() {
		t.Fatal("a complete root was refused", err)
	}
	for name, edit := range map[string]func(*Root){
		"repository": func(r *Root) { r.Writes.Repository = nil },
		"native":     func(r *Root) { r.Writes.Native = nil },
		"scratch":    func(r *Root) { r.Writes.Scratch = nil },
		"digester":   func(r *Root) { r.Writes.Digester = nil },
	} {
		r := completeRoot()
		edit(&r)
		if r.Ready() {
			t.Fatal("ready without", name)
		}
	}
}

// Only the composing root itself is served: another root of the same values is
// another one, and no root is none.
func TestRootServesOnlyItself(t *testing.T) {
	r, own := completeRoot(), &composingRoot{"root"}
	r.ID = RootOf(own)
	if !r.Serves(RootOf(own)) || r.Serves(RootOf(&composingRoot{"root"})) || r.Serves(RootID{}) || r.Serves(RootOf((*composingRoot)(nil))) {
		t.Fatal("another root was served")
	}
	if (&Root{}).Serves(RootID{}) {
		t.Fatal("no root was served")
	}
}

func TestRootIsReadWhenCalled(t *testing.T) {
	r := completeRoot()
	name, clock := "owner", port.Clock(nil)
	r.Identity = func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "profile", OwnerID: name, ComputerID: "computer"}
	}
	r.Clock = func() port.Clock { return clock }
	if id, held := r.Held(); id.OwnerID != "owner" || held != r.Fallback {
		t.Fatal("a root without a clock", id, held)
	}
	name, clock = "later", &testClock{time.Unix(2, 0)}
	if id, held := r.Held(); id != r.Identity() || held != clock {
		t.Fatal("held", id, held)
	}
	m := r.Settings()
	if m.OwnerID != "later" || m.ProfileID != "profile" || m.ComputerID != "computer" || m.Clock != clock || m.Fallback != r.Fallback ||
		m.Repository != r.Writes.Repository || m.Native != r.Writes.Native || m.Digester != r.Writes.Digester || m.Gate == nil {
		t.Fatal("settings", m)
	}
}

// The self-test and its engines work for one owner, though the root's identity
// changes between two reads.
func TestEnginesAreOfOneIdentity(t *testing.T) {
	r, reads := completeRoot(), 0
	r.Identity = func() authority.PublicationIdentity {
		reads++
		return authority.PublicationIdentity{ProfileID: "profile", OwnerID: fmt.Sprint("owner-", reads), ComputerID: "computer"}
	}
	id, engines := r.Engines()
	if own, ok := engines.(SelfTest); !ok || own.OwnerID != id.OwnerID || id.OwnerID != "owner-1" {
		t.Fatal(id, engines)
	}
}

// An owner that lost its root has no engines, identity or clock.
func TestRootlessOwnerHoldsNothing(t *testing.T) {
	r := Root{Writes: completeRoot().Writes}
	if id, engines := r.Engines(); engines != nil || !reflect.DeepEqual(id, authority.PublicationIdentity{}) {
		t.Fatal(id, engines)
	}
	if id, clock := r.Held(); !reflect.DeepEqual(id, authority.PublicationIdentity{}) || clock != nil {
		t.Fatal(id, clock)
	}
}
