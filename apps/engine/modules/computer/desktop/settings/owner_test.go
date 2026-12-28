package settings

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

type ownerRoot struct{ name string }

type ownerClock struct{ at time.Time }

func (c ownerClock) Now() time.Time { return c.at }

func ownerWrites() capability.MutationOwners {
	return capability.MutationOwners{Repository: struct{ repo.MutationRepository }{}, Native: struct{ store.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
}

// ownerDependencies is one complete root: its identity, its claim set and the
// write owners.
func ownerDependencies(t *testing.T) OwnerDependencies {
	t.Helper()
	claims, err := operationsvc.New(operationsvc.Dependencies{Gate: &sync.Mutex{}, Revoked: func() bool { return false },
		Valid: func(string) bool { return true }, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	return OwnerDependencies{Root: &ownerRoot{"root"},
		Identity: func() repo.PublicationIdentity {
			return repo.PublicationIdentity{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
		},
		Renew: func(context.Context) error { return nil },
		Authority: func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error) {
			return nil, errors.New("authority")
		},
		Clock: func() port.Clock { return nil }, Fallback: ownerClock{time.Unix(1, 0)},
		Claim: func(id string) error {
			_, err := claims.Claim(context.Background(), operationsvc.ClaimCommand{OperationID: id})
			return err
		},
		Claims: claims, Writes: ownerWrites()}
}

func composedOwner(t *testing.T) *Owner {
	t.Helper()
	owner, err := NewOwner(ownerDependencies(t))
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestOwnerNeedsAnIdentifiedRootAndCompleteWriteOwners(t *testing.T) {
	for name, edit := range map[string]func(*OwnerDependencies){
		"root":         func(d *OwnerDependencies) { d.Root = nil },
		"typed nil":    func(d *OwnerDependencies) { d.Root = (*ownerRoot)(nil) },
		"value root":   func(d *OwnerDependencies) { d.Root = ownerRoot{"root"} },
		"uncomparable": func(d *OwnerDependencies) { d.Root = []string{"root"} },
		"identity":     func(d *OwnerDependencies) { d.Identity = nil },
		"renew":        func(d *OwnerDependencies) { d.Renew = nil },
		"authority":    func(d *OwnerDependencies) { d.Authority = nil },
		"clock":        func(d *OwnerDependencies) { d.Clock = nil },
		"fallback":     func(d *OwnerDependencies) { d.Fallback = nil },
		"profile": func(d *OwnerDependencies) {
			d.Identity = func() repo.PublicationIdentity {
				return repo.PublicationIdentity{OwnerID: "owner", ComputerID: "computer"}
			}
		},
		"repository": func(d *OwnerDependencies) { d.Writes.Repository = nil },
		"native":     func(d *OwnerDependencies) { d.Writes.Native = nil },
		"digester":   func(d *OwnerDependencies) { d.Writes.Digester = nil },
		"claim set":  func(d *OwnerDependencies) { d.Claims = nil },
		"claim":      func(d *OwnerDependencies) { d.Claim = nil },
	} {
		d := ownerDependencies(t)
		edit(&d)
		if owner, err := NewOwner(d); owner != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Error(name, owner, err)
		}
	}
	owner := composedOwner(t)
	if owner.Records == nil || owner.SelfTest == nil || !owner.ready() {
		t.Fatal("a complete root composed no ledger")
	}
	owner.Writes.Digester = nil
	if owner.ready() {
		t.Fatal("the ledger did not read the write owners it holds now")
	}
}

// A runtime without a mutation owner is a nil owner: every surface is the zero
// one, which refuses, and retirement has nothing to do.
func TestAbsentOwnerHasNoSurface(t *testing.T) {
	var absent *Owner
	if !reflect.DeepEqual(absent.Scratch(), selftestsvc.Scratch{}) {
		t.Fatal("an absent owner has scratch effects")
	}
	records, joined, writes := absent.Writer(nil)
	if records != nil || joined || writes != (capability.MutationOwners{}) || absent.Joined(nil) {
		t.Fatal("an absent owner writes", records, joined, writes)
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
	if out, err := absent.Delivery(&exchangeStore{}); out != nil || !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal("delivery", out, err)
	}
}

// Only the composing root itself is joined: another root of the same identity
// never writes through this owner.
func TestOwnerJoinsOnlyItsOwnRoot(t *testing.T) {
	owner := composedOwner(t)
	records, joined, writes := owner.Writer(owner.Root)
	if records == nil || !joined || writes != owner.Writes {
		t.Fatal("own root", records, joined, writes)
	}
	if _, joined, _ = owner.Writer(&ownerRoot{"root"}); joined || owner.Joined(&ownerRoot{"root"}) || owner.Joined(nil) {
		t.Fatal("another root was joined")
	}
}

func TestOwnerReadsItsRootWhenCalled(t *testing.T) {
	d := ownerDependencies(t)
	name, clock := "owner", port.Clock(nil)
	d.Identity = func() repo.PublicationIdentity {
		return repo.PublicationIdentity{ProfileID: "profile", OwnerID: name, ComputerID: "computer"}
	}
	d.Clock = func() port.Clock { return clock }
	var requested connector.Publication
	d.Authority = func(_ context.Context, publication connector.Publication) (capability.CurrentOwnerApproval, error) {
		requested = publication
		return nil, nil
	}
	owner, err := NewOwner(d)
	if err != nil {
		t.Fatal(err)
	}
	name, clock = "later", ownerClock{time.Unix(2, 0)}
	m, scratch := owner.Mutation(), owner.Scratch()
	if m.OwnerID != "later" || m.ProfileID != "profile" || m.ComputerID != "computer" || m.Clock != clock || m.Fallback != d.Fallback {
		t.Fatal("adapter", m)
	}
	engines, ok := scratch.Engines.(mutationsvc.SelfTest)
	if !ok || engines.OwnerID != "later" || engines.ProfileID != "profile" || engines.ComputerID != "computer" || engines.Repository != d.Writes.Repository || engines.Gate == nil {
		t.Fatal("engines", engines)
	}
	if scratch.Service != owner.SelfTest || scratch.Identity.OwnerID != "later" || scratch.Identity.ProfileID != "profile" ||
		scratch.Identity.ComputerID != "computer" || engines.Clock != clock || engines.Fallback != d.Fallback || engines.Renew == nil ||
		scratch.Repository != d.Writes.Repository || scratch.Native != d.Writes.Native || engines.Digester != d.Writes.Digester {
		t.Fatal("scratch", scratch)
	}
	want := connector.Publication{Fence: "1", StoreRevision: "2", SettingsRevision: "3", Generation: "4", ApprovalDigest: "5", PublishOperationID: "6"}
	if _, err := engines.Authority(context.Background(), want); err != nil || requested != want {
		t.Fatal("authority", requested, err)
	}
	requested = connector.Publication{}
	if _, err := m.Authority(context.Background(), want); err != nil || requested != want {
		t.Fatal("authority of an edit", requested, err)
	}
}

// An owner that lost its root keeps its service and write owners but has no
// authority, so its scratch effects and its delivery refuse.
func TestOwnerWithoutItsRootHasNoAuthority(t *testing.T) {
	owner := composedOwner(t)
	owner.OwnerDependencies = OwnerDependencies{Writes: owner.Writes}
	scratch := owner.Scratch()
	if scratch.Service == nil || scratch.Repository == nil || scratch.Engines != nil || scratch.Identity.OwnerID != "" {
		t.Fatal("rootless scratch", scratch)
	}
	if out, err := owner.Delivery(&exchangeStore{}); out != nil || !errors.Is(err, delivery.ErrInvalid) {
		t.Fatal("rootless delivery", out, err)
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
	owner, err := NewOwner(d)
	if err != nil {
		t.Fatal(err)
	}
	edits := owner.Edits()
	edit := capability.EditInput{Authority: connector.Publication{Fence: "1", StoreRevision: "1", SettingsRevision: "1", Generation: "1",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publish"}, WorkspaceID: "work",
		Operation: state.Edit{RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []state.TextEdit{{OldText: "a", NewText: "b"}}}}
	owner.Writes.Digester = nil
	out, err := edits.Execute(context.Background(), capability.EditSelection{OperationID: "op"}, edit)
	if out != nil || err == nil || err.Error() != "COMPUTER_INVALID_REQUEST (contract)" || renewed != 0 || claimed != 0 {
		t.Fatal(out, err, renewed, claimed)
	}
}

func TestOwnerStepsOfRetirementAndClose(t *testing.T) {
	owner := composedOwner(t)
	for i, step := range []func() error{owner.StopSelfTest, owner.JoinSelfTest, owner.JoinCollectors} {
		if err := step(); err != nil {
			t.Fatal("close step", i, err)
		}
	}
	retired := composedOwner(t)
	if refusal, _, err := composedOwner(t).AdmitEdit(context.Background(), "edit", ledger.Edit{}); refusal != ledger.Admitted || err != nil {
		t.Fatal("an active owner admits no edit", refusal, err)
	}
	if err := retired.Retire(); err != nil {
		t.Fatal(err)
	}
	if refusal, _, err := retired.AdmitEdit(context.Background(), "edit", ledger.Edit{}); refusal != ledger.Frozen || err != nil {
		t.Fatal("retirement left the ledger open", refusal, err)
	}
	d := ownerDependencies(t)
	d.Identity = func() repo.PublicationIdentity {
		return repo.PublicationIdentity{ProfileID: "00000000-0000-4000-8000-000000000001", OwnerID: "owner", ComputerID: "00000000-0000-4000-8000-000000000002"}
	}
	complete, err := NewOwner(d)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := complete.Delivery(&exchangeStore{}); out == nil || err != nil {
		t.Fatal("delivery", out, err)
	}
}

func TestQualifiedNeedsAnIdentifiedRootAndEveryWriteOwner(t *testing.T) {
	complete := capability.MutationOwners{Repository: struct{ repo.MutationRepository }{}, Native: struct{ store.MutableWorkspace }{}, Digester: struct{ client.MutationDigester }{}}
	if err := Qualified("profile", "owner", "computer", complete); err != nil {
		t.Fatal(err)
	}
	repository, native, digester := complete, complete, complete
	repository.Repository, native.Native, digester.Digester = nil, nil, nil
	for name, err := range map[string]error{
		"profile":    Qualified("", "owner", "computer", complete),
		"owner":      Qualified("profile", "", "computer", complete),
		"computer":   Qualified("profile", "owner", "", complete),
		"repository": Qualified("profile", "owner", "computer", repository),
		"native":     Qualified("profile", "owner", "computer", native),
		"digester":   Qualified("profile", "owner", "computer", digester),
	} {
		if !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}
