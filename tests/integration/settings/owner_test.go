package settings_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

type ownerRoot struct{ name string }

type ownerClock struct{ at time.Time }

func (c ownerClock) Now() time.Time { return c.at }

func ownerWrites() computercapability.MutationOwners {
	return computercapability.MutationOwners{Repository: struct{ repo.MutationJournal }{}, Native: struct{ store.MutableWorkspace }{}, Scratch: struct{ store.ScratchWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
}

// ownerInputs is one complete root, its claim set and the write owners.
type ownerInputs struct {
	mutationsvc.Root
	Claim  func(string) error
	Claims *claimcap.Capability
}

func ownerDependencies(t *testing.T) ownerInputs {
	t.Helper()
	claims, err := claimcap.New(claimcap.Dependencies{Gate: &sync.Mutex{}, Revoked: func() bool { return false },
		Valid: func(string) bool { return true }, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	return ownerInputs{Root: mutationsvc.Root{ID: mutationsvc.RootOf(&ownerRoot{"root"}),
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
		},
		Renew: func(context.Context) error { return nil },
		Authority: func(context.Context, connectorwire.Publication) (computercapability.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		},
		Clock: func() port.Clock { return nil }, Fallback: ownerClock{time.Unix(1, 0)}, Writes: ownerWrites()},
		Claim: func(id string) error {
			_, err := claims.Claim(context.Background(), claimcap.ClaimCommand{OperationID: id})
			return err
		},
		Claims: claims}
}

func TestOwnerNeedsAnIdentifiedRootAndCompleteWriteOwners(t *testing.T) {
	for name, edit := range map[string]func(*ownerInputs){
		"root":      func(d *ownerInputs) { d.ID = mutationsvc.RootID{} },
		"typed nil": func(d *ownerInputs) { d.ID = mutationsvc.RootOf((*ownerRoot)(nil)) },
		"identity":  func(d *ownerInputs) { d.Identity = nil },
		"renew":     func(d *ownerInputs) { d.Renew = nil },
		"authority": func(d *ownerInputs) { d.Authority = nil },
		"clock":     func(d *ownerInputs) { d.Clock = nil },
		"fallback":  func(d *ownerInputs) { d.Fallback = nil },
		"profile": func(d *ownerInputs) {
			d.Identity = func() authority.PublicationIdentity {
				return authority.PublicationIdentity{OwnerID: "owner", ComputerID: "computer"}
			}
		},
		"repository": func(d *ownerInputs) { d.Writes.Repository = nil },
		"native":     func(d *ownerInputs) { d.Writes.Native = nil },
		"scratch":    func(d *ownerInputs) { d.Writes.Scratch = nil },
		"digester":   func(d *ownerInputs) { d.Writes.Digester = nil },
		"claim set":  func(d *ownerInputs) { d.Claims = nil },
		"claim":      func(d *ownerInputs) { d.Claim = nil },
	} {
		d := ownerDependencies(t)
		edit(&d)
		if owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims); owner != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, owner, err)
		}
	}
	d := ownerDependencies(t)
	owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if owner.Capability == nil || owner.SelfTest == nil || !owner.Ready() {
		t.Fatal("a complete root composed no ledger")
	}
	owner.Writes.Digester = nil
	if owner.Ready() {
		t.Fatal("the ledger did not read the write owners it holds now")
	}
}

// A runtime without a mutation owner is a nil owner: every surface is the zero
// one, which refuses, and retirement has nothing to do.
func TestAbsentOwnerHasNoSurface(t *testing.T) {
	absent, err := container.WriteOwner(mutationsvc.Root{}, nil, nil)
	if absent != nil || err == nil {
		t.Fatal("expected a nil owner", err)
	}
	if !reflect.DeepEqual(absent.Scratch(), selftestsvc.Scratch{}) {
		t.Fatal("an absent owner has scratch effects")
	}
	if edits, commands := absent.EditWriter(mutationsvc.RootID{}), absent.CommandWriter(); edits != (mutationsvc.Writer{}) || commands != (processsvc.Writer{}) || absent.Joined(mutationsvc.RootID{}) {
		t.Fatal("an absent owner writes", edits, commands)
	}
	if err := absent.Retire(); err != nil {
		t.Fatal(err)
	}
	const invalid = "COMPUTER_INVALID_REQUEST (contract)"
	if _, err := absent.Edits().Execute(context.Background(), delivery.Selection{}, delivery.EditInput{}); err == nil || err.Error() != invalid {
		t.Fatal("edit", err)
	}
	if _, err := absent.Edits().Observe(context.Background(), delivery.Selection{}, delivery.Observation{}); err == nil || err.Error() != invalid {
		t.Fatal("observe", err)
	}
	// The store has nothing behind it: a load or a save would panic.
	if out, err := absent.Delivery(&exchangeStore{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
		t.Fatal("delivery", out, err)
	}
}

// Only the composing root itself is joined: another root of the same identity
// never writes through this owner.
func TestOwnerJoinsOnlyItsOwnRoot(t *testing.T) {
	d := ownerDependencies(t)
	owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	writer := owner.EditWriter(owner.ID)
	if writer.Records == nil || !writer.Joined || writer.Repository != owner.Writes.Repository || writer.Native != owner.Writes.Native || writer.Digester != owner.Writes.Digester {
		t.Fatal("own root", writer)
	}
	another := mutationsvc.RootOf(&ownerRoot{"root"})
	if owner.EditWriter(another).Joined || owner.Joined(another) || owner.Joined(mutationsvc.RootID{}) {
		t.Fatal("another root was joined")
	}
}

func TestOwnerReadsItsRootWhenCalled(t *testing.T) {
	d := ownerDependencies(t)
	name, clock := "owner", port.Clock(nil)
	d.Identity = func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "profile", OwnerID: name, ComputerID: "computer"}
	}
	d.Clock = func() port.Clock { return clock }
	var requested connectorwire.Publication
	d.Authority = func(_ context.Context, publication connectorwire.Publication) (computercapability.CurrentOwnerApproval, error) {
		requested = publication
		return nil, nil
	}
	owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	name, clock = "later", ownerClock{time.Unix(2, 0)}
	m, scratch := owner.Settings(), owner.Scratch()
	if m.OwnerID != "later" || m.ProfileID != "profile" || m.ComputerID != "computer" || m.Clock != clock || m.Fallback != d.Fallback {
		t.Fatal("adapter", m)
	}
	engines, ok := scratch.Engines.(mutationsvc.SelfTest)
	if !ok || engines.OwnerID != "later" || engines.ProfileID != "profile" || engines.ComputerID != "computer" || engines.Repository != d.Writes.Repository || engines.Gate == nil {
		t.Fatal("engines", engines)
	}
	if scratch.Service != owner.SelfTest || scratch.Identity.OwnerID != "later" || scratch.Identity.ProfileID != "profile" ||
		scratch.Identity.ComputerID != "computer" || engines.Clock != clock || engines.Fallback != d.Fallback || engines.Renew == nil ||
		scratch.Repository != d.Writes.Repository || scratch.Native != d.Writes.Scratch || engines.Digester != d.Writes.Digester {
		t.Fatal("scratch", scratch)
	}
	want := connectorwire.Publication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: "5", PublishOperationID: "6"}
	if _, err := engines.Authority(context.Background(), want); err != nil || requested != want {
		t.Fatal("authority", requested, err)
	}
	requested = connectorwire.Publication{}
	if _, err := m.Authority(context.Background(), want); err != nil || requested != want {
		t.Fatal("authority of an edit", requested, err)
	}
}

// An owner that lost its root keeps its service and write owners but has no
// authority, so its scratch effects and its delivery refuse.
func TestOwnerWithoutItsRootHasNoAuthority(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = func(context.Context) error { renewed++; return nil }
	d.Claim = func(string) error { claimed++; return nil }
	owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	owner.Root = mutationsvc.Root{Writes: owner.Writes}
	scratch := owner.Scratch()
	if scratch.Service == nil || scratch.Repository == nil || scratch.Engines != nil || scratch.Identity.OwnerID != "" {
		t.Fatal("rootless scratch", scratch)
	}
	if out, err := owner.Delivery(&exchangeStore{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
		t.Fatal("rootless delivery", out, err)
	}
	// The refused composition reached no engine, and its store has nothing behind
	// it: a load or a save would panic.
	if renewed != 0 || claimed != 0 {
		t.Fatal("rootless delivery had an effect", renewed, claimed)
	}
}

type exchangeStore struct{ delivery.Store }

// The edits read the write owners at each call: an owner that lost its digester
// after they were composed refuses before it renews, admits or claims anything.
func TestComposedEditsRefuseWithoutTheDigester(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = func(context.Context) error { renewed++; return nil }
	d.Claim = func(string) error { claimed++; return nil }
	owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	edits := owner.Edits()
	edit := delivery.EditInput{Authority: connectorwire.Publication{Fence: "1", StoreRevision: "1", SettingsRevision: "1", Generation: "1",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publish"}, WorkspaceID: "work",
		Operation: state.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []state.TextEdit{{OldText: "a", NewText: "b"}}}}
	owner.Writes.Digester = nil
	out, err := edits.Execute(context.Background(), delivery.Selection{OperationID: "op"}, edit)
	if out != nil || err == nil || err.Error() != "COMPUTER_INVALID_REQUEST (contract)" || renewed != 0 || claimed != 0 {
		t.Fatal(out, err, renewed, claimed)
	}
}

func TestOwnerStepsOfRetirementAndClose(t *testing.T) {
	d := ownerDependencies(t)
	owner, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	for i, step := range []func() error{owner.StopSelfTest, owner.JoinSelfTest, owner.JoinCollectors} {
		if err := step(); err != nil {
			t.Fatal("close step", i, err)
		}
	}
	d = ownerDependencies(t)
	retired, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	d = ownerDependencies(t)
	active, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if refusal, _, err := active.AdmitEdit(context.Background(), "edit", ledger.Edit{}); refusal != ledger.Admitted || err != nil {
		t.Fatal("an active owner admits no edit", refusal, err)
	}
	if err := retired.Retire(); err != nil {
		t.Fatal(err)
	}
	if refusal, _, err := retired.AdmitEdit(context.Background(), "edit", ledger.Edit{}); refusal != ledger.Frozen || err != nil {
		t.Fatal("retirement left the ledger open", refusal, err)
	}
	d = ownerDependencies(t)
	d.Identity = func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "00000000-0000-4000-8000-000000000001", OwnerID: "owner", ComputerID: "00000000-0000-4000-8000-000000000002"}
	}
	complete, err := container.WriteOwner(d.Root, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := complete.Delivery(&exchangeStore{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
}
