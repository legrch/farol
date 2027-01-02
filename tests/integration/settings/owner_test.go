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
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	mutationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	lockclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/lock"
	"github.com/legrch/farol/tests/support/computerfixture"
)

type ownerRoot struct {
	name string
}

type ownerClock struct {
	at time.Time
}

func (c ownerClock) Now() time.Time { return c.at }

func ownerWrites() capabilityport.MutationOwners {
	return capabilityport.MutationOwners{
		Repository: struct {
			repoport.MutationJournal
		}{},
		Native: struct {
			clientport.MutableWorkspace
		}{},
		Digester: struct {
			clientport.MutationDigester
		}{},
	}
}

// ownerInputs is one complete root, its claim set and the write owners.
type ownerInputs struct {
	mutationcap.Deps
	Claim  capabilityport.Operations
	Claims *claimcap.Capability
}

func ownerDependencies(t *testing.T) ownerInputs {
	t.Helper()
	claims, err := claimcap.New(claimcap.Deps{
		Gate:    &sync.Mutex{},
		Revoked: computerfixture.Revoked(func() bool { return false }),
	})
	if err != nil {
		t.Fatal(err)
	}
	return ownerInputs{Deps: mutationcap.Deps{
		ID: mutationcap.RootOf(&ownerRoot{"root"}),
		Identity: computerfixture.Identity(func() authority.PublicationIdentity {
			return authority.PublicationIdentity{
				ProfileID:  "profile",
				OwnerID:    "owner",
				ComputerID: "computer",
			}
		}),
		Renew: computerfixture.Refresh(func(context.Context) error { return nil }),
		Authority: computerfixture.Approval(func(context.Context, identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		}),
		Clock:    computerfixture.Clock(func() clock.Clock { return nil }),
		Fallback: ownerClock{time.Unix(1, 0)},
		Gate:     lockclient.Client{},
		Writes:   ownerWrites(),
	},
		Claim: computerfixture.Consume(func(id string) error {
			err := claims.Claim(context.Background(), id)
			return err
		}),
		Claims: claims}
}

func TestOwnerNeedsAnIdentifiedRootAndCompleteWriteOwners(t *testing.T) {
	for name, edit := range map[string]func(*ownerInputs){
		"root":      func(d *ownerInputs) { d.ID = mutationcap.RootID{} },
		"typed nil": func(d *ownerInputs) { d.ID = mutationcap.RootOf((*ownerRoot)(nil)) },
		"profile": func(d *ownerInputs) {
			d.Identity = computerfixture.Identity(func() authority.PublicationIdentity {
				return authority.PublicationIdentity{
					OwnerID:    "owner",
					ComputerID: "computer",
				}
			})
		},
		"repository": func(d *ownerInputs) { d.Writes.Repository = nil },
		"native":     func(d *ownerInputs) { d.Writes.Native = nil },
		"digester":   func(d *ownerInputs) { d.Writes.Digester = nil },
		"claim set":  func(d *ownerInputs) { d.Claims = nil },
	} {
		d := ownerDependencies(t)
		edit(&d)
		if owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims); owner != nil || !reflect.DeepEqual(err, workspace.Unavailable()) {
			t.Error(name, owner, err)
		}
	}
	d := ownerDependencies(t)
	owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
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

// A root that misses an input is a mistake in the assembly: it stops the
// container, which names the owner and the input.
func TestOwnerWithoutAnInputStopsTheAssembly(t *testing.T) {
	var unset *ownerClock
	for name, row := range map[string]struct {
		missing string
		edit    func(*ownerInputs)
	}{
		"identity": {
			missing: "mutation: missing Identity",
			edit:    func(d *ownerInputs) { d.Identity = nil },
		},
		"renew": {
			missing: "mutation: missing Renew",
			edit:    func(d *ownerInputs) { d.Renew = nil },
		},
		"authority": {
			missing: "mutation: missing Authority",
			edit:    func(d *ownerInputs) { d.Authority = nil },
		},
		"clock": {
			missing: "mutation: missing Clock",
			edit:    func(d *ownerInputs) { d.Clock = nil },
		},
		"fallback": {
			missing: "mutation: missing Fallback",
			edit:    func(d *ownerInputs) { d.Fallback = nil },
		},
		"fallback as a nil pointer": {
			missing: "mutation: missing Fallback",
			edit:    func(d *ownerInputs) { d.Fallback = unset },
		},
		"gate": {
			missing: "mutation: missing Gate",
			edit:    func(d *ownerInputs) { d.Gate = nil },
		},
		"claim": {
			missing: "owner: missing Claim",
			edit:    func(d *ownerInputs) { d.Claim = nil },
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := ownerDependencies(t)
			row.edit(&d)
			defer func() {
				want := "computer/app/capabilities/" + row.missing
				if got := recover(); got != want {
					t.Fatalf("panic = %v, want %q", got, want)
				}
			}()
			owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
			t.Error("an incomplete root was assembled", owner, err)
		})
	}
}

// A runtime without a mutation owner is a nil owner: every surface is the zero
// one, which refuses, and retirement has nothing to do.
func TestAbsentOwnerHasNoSurface(t *testing.T) {
	absent, err := container.WriteOwner(mutationcap.Deps{}, nil, nil)
	if absent != nil || err == nil {
		t.Fatal("expected a nil owner", err)
	}
	if edits, commands := absent.EditWriter(mutationcap.RootID{}), absent.CommandWriter(); edits != (writecap.Writer{}) || commands != (commandcap.Writer{}) || absent.EditWriter(mutationcap.RootID{}).Joined {
		t.Fatal("an absent owner writes", edits, commands)
	}
	if err := absent.Retire(); err != nil {
		t.Fatal(err)
	}
	const invalid = "COMPUTER_INVALID_REQUEST (contract)"
	if _, err := absent.Edits().Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
		Selected: mutation.SettingsSelection{},
		Input:    capabilityport.EditInput{},
	}); err == nil || err.Error() != invalid {
		t.Fatal("edit", err)
	}
	if _, err := absent.Edits().Observe(context.Background(), capabilityport.SettingsEditsObserveParams{
		Selected:    mutation.SettingsSelection{},
		Observation: capabilityport.EditObservation{},
	}); err == nil || err.Error() != invalid {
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
	owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	writer := owner.EditWriter(owner.ID)
	if writer.Records == nil || !writer.Joined || writer.Engine == nil || writer.Digester != owner.Writes.Digester {
		t.Fatal("own root", writer)
	}
	another := mutationcap.RootOf(&ownerRoot{"root"})
	if owner.EditWriter(another).Joined || owner.EditWriter(mutationcap.RootID{}).Joined {
		t.Fatal("another root was joined")
	}
}

func TestOwnerReadsItsRootWhenCalled(t *testing.T) {
	d := ownerDependencies(t)
	name, now := "owner", clock.Clock(nil)
	d.Identity = computerfixture.Identity(func() authority.PublicationIdentity {
		return authority.PublicationIdentity{
			ProfileID:  "profile",
			OwnerID:    name,
			ComputerID: "computer",
		}
	})
	d.Clock = computerfixture.Clock(func() clock.Clock { return now })
	var requested identity.Publication
	d.Authority = computerfixture.Approval(func(_ context.Context, publication identity.Publication) (capabilityport.CurrentOwnerApproval, error) {
		requested = publication
		return nil, nil
	})
	owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	name, now = "later", ownerClock{time.Unix(2, 0)}
	m, ok := owner.EditWriter(owner.ID).Engine.(capabilityport.SettingsEngine)
	if !ok {
		t.Fatal("the writer's engine makes no settings edit")
	}
	want := identity.Publication{
		Fence:              "1",
		StoreRevision:      "2",
		SettingsRevision:   "3",
		Generation:         "4",
		ApprovalDigest:     "5",
		PublishOperationID: "6",
	}
	// The authority answers no approval, so the engine opens nothing.
	if out, err := m.Open(context.Background(), capabilityport.SettingsOpenParams{
		Operation:   "op",
		Generation:  4,
		Publication: want,
	}); out != nil || err == nil || requested != want {
		t.Fatal("authority of an edit", out, requested, err)
	}
}

// An owner that lost its root keeps its write owners but has no authority, so
// its delivery refuses.
func TestOwnerWithoutItsRootHasNoAuthority(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = computerfixture.Refresh(func(context.Context) error { renewed++; return nil })
	d.Claim = computerfixture.Consume(func(string) error { claimed++; return nil })
	owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	owner.Deps = mutationcap.Deps{Writes: owner.Writes}
	if out, err := owner.Delivery(&exchangeStore{}); out != nil || err == nil || err.Error() != "settings_delivery_invalid" {
		t.Fatal("rootless delivery", out, err)
	}
	// The refused composition reached no engine, and its store has nothing behind
	// it: a load or a save would panic.
	if renewed != 0 || claimed != 0 {
		t.Fatal("rootless delivery had an effect", renewed, claimed)
	}
}

type exchangeStore struct {
	repoport.Deliveries
}

// The edits read the write owners at each call: an owner that lost its digester
// after they were composed refuses before it renews, admits or claims anything.
func TestComposedEditsRefuseWithoutTheDigester(t *testing.T) {
	d := ownerDependencies(t)
	renewed, claimed := 0, 0
	d.Renew = computerfixture.Refresh(func(context.Context) error { renewed++; return nil })
	d.Claim = computerfixture.Consume(func(string) error { claimed++; return nil })
	owner, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	edits := owner.Edits()
	edit := capabilityport.EditInput{
		Authority: identity.Publication{
			Fence:              "1",
			StoreRevision:      "1",
			SettingsRevision:   "1",
			Generation:         "1",
			ApprovalDigest:     strings.Repeat("a", 64),
			PublishOperationID: "publish",
		},
		WorkspaceID: "work",
		Operation: mutation.Edit{
			RelativePath:   "note.md",
			ExpectedSHA256: strings.Repeat("b", 64),
			Edits: []mutation.TextEdit{{
				OldText: "a",
				NewText: "b",
			}},
		},
	}
	owner.Writes.Digester = nil
	out, err := edits.Execute(context.Background(), capabilityport.SettingsEditsExecuteParams{
		Selected: mutation.SettingsSelection{OperationID: "op"},
		Input:    edit,
	})
	if out != nil || err == nil || err.Error() != "COMPUTER_INVALID_REQUEST (contract)" || renewed != 0 || claimed != 0 {
		t.Fatal(out, err, renewed, claimed)
	}
}

func TestOwnerStepsOfRetirementAndClose(t *testing.T) {
	d := ownerDependencies(t)
	retired, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	d = ownerDependencies(t)
	active, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if admitted, err := active.AdmitEdit(context.Background(), repoport.EditParams{
		Operation: "edit",
		Edit:      ledger.Edit{},
	}); admitted.Refusal != ledger.Admitted || err != nil {
		t.Fatal("an active owner admits no edit", admitted.Refusal, err)
	}
	if err := retired.Retire(); err != nil {
		t.Fatal(err)
	}
	if admitted, err := retired.AdmitEdit(context.Background(), repoport.EditParams{
		Operation: "edit",
		Edit:      ledger.Edit{},
	}); admitted.Refusal != ledger.Frozen || err != nil {
		t.Fatal("retirement left the ledger open", admitted.Refusal, err)
	}
	d = ownerDependencies(t)
	d.Identity = computerfixture.Identity(func() authority.PublicationIdentity {
		return authority.PublicationIdentity{
			ProfileID:  "00000000-0000-4000-8000-000000000001",
			OwnerID:    "owner",
			ComputerID: "00000000-0000-4000-8000-000000000002",
		}
	})
	complete, err := container.WriteOwner(d.Deps, d.Claim, d.Claims)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := complete.Delivery(&exchangeStore{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
}
