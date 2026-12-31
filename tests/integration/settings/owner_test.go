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
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type ownerRoot struct{ name string }

type ownerClock struct{ at time.Time }

func (c ownerClock) Now() time.Time { return c.at }

func ownerWrites() capability.MutationOwners {
	return capability.MutationOwners{Repository: struct{ repo.MutationJournal }{}, Native: struct{ client.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
}

// ownerInputs is one complete root, its claim set and the write owners.
type ownerInputs struct {
	mutationcap.Dependencies
	Claim  func(string) error
	Claims *claim.Capability
}

func ownerDependencies(t *testing.T) ownerInputs {
	t.Helper()
	claims, err := claim.New(claim.Dependencies{Gate: &sync.Mutex{}, Revoked: func() bool { return false },
		Valid: func(string) bool { return true }, Unavailable: workspace.Unavailable})
	if err != nil {
		t.Fatal(err)
	}
	return ownerInputs{Dependencies: mutationcap.Dependencies{ID: mutationcap.RootOf(&ownerRoot{"root"}),
		Identity: func() authority.PublicationIdentity {
			return authority.PublicationIdentity{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
		},
		Renew: func(context.Context) error { return nil },
		Authority: func(context.Context, wire.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		},
		Clock: func() port.Clock { return nil }, Fallback: ownerClock{time.Unix(1, 0)}, Writes: ownerWrites()},
		Claim: func(id string) error {
			_, err := claims.Claim(context.Background(), claim.ClaimCommand{OperationID: id})
			return err
		},
		Claims: claims}
}

func TestOwnerNeedsAnIdentifiedRootAndCompleteWriteOwners(t *testing.T) {
	for name, edit := range map[string]func(*ownerInputs){
		"root":      func(d *ownerInputs) { d.ID = mutationcap.RootID{} },
		"typed nil": func(d *ownerInputs) { d.ID = mutationcap.RootOf((*ownerRoot)(nil)) },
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
		"digester":   func(d *ownerInputs) { d.Writes.Digester = nil },
		"claim set":  func(d *ownerInputs) { d.Claims = nil },
		"claim":      func(d *ownerInputs) { d.Claim = nil },
	} {
		d := ownerDependencies(t)
		edit(&d)
		if owner, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims); owner != nil || !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Error(name, owner, err)
		}
	}
	d := ownerDependencies(t)
	owner, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if owner.Capability == nil || !owner.Ready() {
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
	absent, err := container.WriteOwner(mutationcap.Dependencies{}, nil, nil)
	if absent != nil || err == nil {
		t.Fatal("expected a nil owner", err)
	}
	if edits, commands := absent.EditWriter(mutationcap.RootID{}), absent.CommandWriter(); edits != (write.Writer{}) || commands != (command.Writer{}) || absent.Joined(mutationcap.RootID{}) {
		t.Fatal("an absent owner writes", edits, commands)
	}
	if err := absent.Retire(); err != nil {
		t.Fatal(err)
	}
	const invalid = "COMPUTER_INVALID_REQUEST (contract)"
	if _, err := absent.Edits().Execute(context.Background(), capability.EditSelection{}, capability.EditInput{}); err == nil || err.Error() != invalid {
		t.Fatal("edit", err)
	}
	if _, err := absent.Edits().Observe(context.Background(), capability.EditSelection{}, capability.EditObservation{}); err == nil || err.Error() != invalid {
		t.Fatal("observe", err)
	}
	// The store has nothing behind it: a load or a save would panic.
	if out, err := absent.Delivery(&exchangeStore{}, &exchangePublication{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
		t.Fatal("delivery", out, err)
	}
}

// Only the composing root itself is joined: another root of the same identity
// never writes through this owner.
func TestOwnerJoinsOnlyItsOwnRoot(t *testing.T) {
	d := ownerDependencies(t)
	owner, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	writer := owner.EditWriter(owner.ID)
	if writer.Records == nil || !writer.Joined || writer.Engine == nil || writer.Digester != owner.Writes.Digester {
		t.Fatal("own root", writer)
	}
	another := mutationcap.RootOf(&ownerRoot{"root"})
	if owner.EditWriter(another).Joined || owner.Joined(another) || owner.Joined(mutationcap.RootID{}) {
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
	var requested wire.Publication
	d.Authority = func(_ context.Context, publication wire.Publication) (capability.CurrentOwnerApproval, error) {
		requested = publication
		return nil, nil
	}
	owner, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	name, clock = "later", ownerClock{time.Unix(2, 0)}
	m, ok := owner.EditWriter(owner.ID).Engine.(capability.SettingsEngine)
	if !ok {
		t.Fatal("the writer's engine makes no settings edit")
	}
	want := wire.Publication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: "5", PublishOperationID: "6"}
	// The authority answers no approval, so the engine opens nothing.
	if out, err := m.Open(context.Background(), "op", 4, want); out != nil || err == nil || requested != want {
		t.Fatal("authority of an edit", out, requested, err)
	}
}

// An owner that lost its root keeps its write owners but has no authority, so
// its delivery refuses.
func TestOwnerWithoutItsRootHasNoAuthority(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = func(context.Context) error { renewed++; return nil }
	d.Claim = func(string) error { claimed++; return nil }
	owner, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	owner.Dependencies = mutationcap.Dependencies{Writes: owner.Writes}
	if out, err := owner.Delivery(&exchangeStore{}, &exchangePublication{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
		t.Fatal("rootless delivery", out, err)
	}
	// The refused composition reached no engine, and its store has nothing behind
	// it: a load or a save would panic.
	if renewed != 0 || claimed != 0 {
		t.Fatal("rootless delivery had an effect", renewed, claimed)
	}
}

type exchangeStore struct{ repo.DeliveryStore }

type exchangePublication struct {
	capability.FolderPublication
}

// The edits read the write owners at each call: an owner that lost its digester
// after they were composed refuses before it renews, admits or claims anything.
func TestComposedEditsRefuseWithoutTheDigester(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = func(context.Context) error { renewed++; return nil }
	d.Claim = func(string) error { claimed++; return nil }
	owner, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	edits := owner.Edits()
	edit := capability.EditInput{Authority: wire.Publication{Fence: "1", StoreRevision: "1", SettingsRevision: "1", Generation: "1",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publish"}, WorkspaceID: "work",
		Operation: mutation.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []mutation.TextEdit{{OldText: "a", NewText: "b"}}}}
	owner.Writes.Digester = nil
	out, err := edits.Execute(context.Background(), capability.EditSelection{OperationID: "op"}, edit)
	if out != nil || err == nil || err.Error() != "COMPUTER_INVALID_REQUEST (contract)" || renewed != 0 || claimed != 0 {
		t.Fatal(out, err, renewed, claimed)
	}
}

func TestOwnerStepsOfRetirementAndClose(t *testing.T) {
	d := ownerDependencies(t)
	retired, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	d = ownerDependencies(t)
	active, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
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
	complete, err := container.WriteOwner(d.Dependencies, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := complete.Delivery(&exchangeStore{}, &exchangePublication{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
}
