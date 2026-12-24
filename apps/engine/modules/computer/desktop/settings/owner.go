package settings

import (
	"cmp"
	"context"
	"reflect"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// OwnerDependencies are what one root supplies its Settings mutation owner. A
// function is read when it is called, so the identity, approval and clock are
// the ones the root holds then.
type OwnerDependencies struct {
	// Root is a pointer to the composing root, so it compares by identity: a
	// connector of any other root is not joined to this owner.
	Root     any
	Identity func() repo.PublicationIdentity
	// Renew refreshes the current approval; Authority resolves the settings
	// authority of a publication.
	Renew     func(context.Context) error
	Authority func(context.Context, wire.ComputerAuthorityPublication) (capability.CurrentOwnerApproval, error)
	// Clock is the root's; Fallback serves a root without one.
	Clock    func() port.Clock
	Fallback port.Clock
	// Claim consumes one operation ID in Claims, the root's one claim set.
	Claim  func(string) error
	Claims *operationsvc.Service
	// Writes are the qualified journal and native owners.
	Writes capability.RelayMutations
}

// Owner composes a qualified exclusive journal/native owner. Its bounded
// operation ledger also owns prepared external connector attempts; closing a
// connector must not discard their uncertainty or retirement fences. It never
// provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile. The
// host route and legacy writer cutover have separate acceptance gates.
type Owner struct {
	OwnerDependencies
	// The one ledger owns the records, their admission state and the one
	// ledger lock; the self-test service owns the self-test state that lock
	// guards and reaches it only through its own view.
	*operationsvc.Records[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]
	SelfTest *selftestsvc.Service
}

// NewOwner composes the owner of an identified root over complete write owners.
func NewOwner(d OwnerDependencies) (*Owner, error) {
	if !d.complete() {
		return nil, workspacect.StoreUnavailable()
	}
	id := d.Identity()
	if err := Qualified(id.ProfileID, id.OwnerID, id.ComputerID, d.Writes); err != nil {
		return nil, err
	}
	o := &Owner{OwnerDependencies: d}
	if err := o.compose(); err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return o, nil
}

// complete reports a root with its own identity and every function the owner
// calls later. A value that is no pointer could equal another root.
func (d OwnerDependencies) complete() bool {
	root := reflect.ValueOf(d.Root)
	return root.Kind() == reflect.Pointer && !root.IsNil() &&
		d.Identity != nil && d.Renew != nil && d.Authority != nil && d.Clock != nil && d.Fallback != nil
}

// compose builds the owner's one ledger and its self-test service: the
// self-test state first, which the ledger's rules read under its lock, then the
// ledger over its own lock and its root's claim set, then the service over its
// own view of that ledger.
func (o *Owner) compose() error {
	gate := func() selftestsvc.Gate { return &sync.Mutex{} }
	state, err := selftestsvc.NewState(gate)
	if err != nil {
		return err
	}
	o.Records, err = operationsvc.NewRecords[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt](operationsvc.LedgerDependencies{Gate: new(sync.Mutex), Claims: o.Claims,
		Staging: operationsvc.Staging{Ready: o.ready, Pending: state.Pending, Parent: state.Parent, Retire: state.Retire}}, o.Claim)
	if err != nil {
		return err
	}
	view, err := o.Stages()
	if err != nil {
		return err
	}
	o.SelfTest, err = selftestsvc.New(selftestsvc.Dependencies{State: state, Ledger: view, Gate: gate, Collectors: func(original string) []string { return selftestsvc.Collectors(original, desktop.ValidID) }, Valid: desktop.ValidID, AfterFunc: context.AfterFunc, Timers: systemclock.System{}})
	return err
}

// The ledger reads this with its lock held, so it takes no lock of the root.
func (o *Owner) ready() bool {
	return o.Writes.Repository != nil && o.Writes.Native != nil && o.Writes.Digester != nil
}

// Mutation is the Settings edit adapter over this owner as it is now. A nil
// owner has the zero adapter, which refuses.
func (o *Owner) Mutation() (m Mutation) {
	if o == nil {
		return m
	}
	id := o.Identity()
	return Mutation{Ledger: o.Records,
		OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID,
		Renew: o.Renew, Authority: o.Authority,
		Repository: o.Writes.Repository, Native: o.Writes.Native, Digester: o.Writes.Digester,
		Clock: o.Clock(), Fallback: o.Fallback}
}

// Edit makes the one attempt of operation through the adapter.
func (o *Owner) Edit(ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) (*wire.ComputerSettingsMutationResponse, error) {
	return o.Mutation().Edit(ctx, operation, in)
}

// Observe reads the outcome of the exact original edit through the adapter.
func (o *Owner) Observe(ctx context.Context, in wire.ComputerSettingsMutationRead) (*wire.ComputerSettingsMutationResponse, error) {
	return o.Mutation().Observe(ctx, in)
}

// Scratch is what the self-test's scratch effects read of one owner, field for
// field the self-test adapter's owner, which composition converts it to.
type Scratch struct {
	Service         *selftestsvc.Service
	Identity        selftestsvc.Owner
	Renew           func(context.Context) error
	Authority       func(context.Context, connector.Publication) (capability.CurrentOwnerApproval, error)
	Repository      repo.MutationRepository
	Native          storeport.MutableWorkspace
	Digester        client.MutationDigester
	Clock, Fallback port.Clock
}

// Scratch is the self-test's view of this owner as it is now. A nil owner has
// the zero value and one without its root has no authority: both refuse.
func (o *Owner) Scratch() (s Scratch) {
	if o == nil {
		return s
	}
	s = Scratch{Service: o.SelfTest, Repository: o.Writes.Repository, Native: o.Writes.Native, Digester: o.Writes.Digester, Fallback: o.Fallback}
	if o.Root == nil {
		return s
	}
	id := o.Identity()
	s.Identity = selftestsvc.Owner{OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID}
	s.Renew, s.Clock = o.Renew, o.Clock()
	s.Authority = func(ctx context.Context, publication connector.Publication) (capability.CurrentOwnerApproval, error) {
		return o.Authority(ctx, publicationToWire(publication))
	}
	return s
}

// Writable is the ledger as a connector writes through it.
type Writable interface {
	repo.ConnectorLedger
	Mutations() (repo.Ledger[*mutationsvc.Attempt], error)
	Processes() (repo.Ledger[*processsvc.Attempt], error)
}

// Writer is this owner as a connector of root writes through it now: its
// ledger, whether it serves that root and its write owners. A nil owner has
// none of them.
func (o *Owner) Writer(root any) (ledger Writable, joined bool, writes capability.RelayMutations) {
	if o == nil {
		return nil, false, writes
	}
	return o.Records, o.Joined(root), o.Writes
}

// Joined reports that this owner serves exactly root.
func (o *Owner) Joined(root any) bool { return o != nil && o.Root == root }

// Retire freezes this owner for retirement; a runtime without one has nothing
// to retire.
func (o *Owner) Retire() error {
	if o == nil {
		return nil
	}
	return Retire(context.Background(), o.SelfTest, o.Records)
}

// StopSelfTest, JoinSelfTest and JoinCollectors are this owner's steps of the
// runtime close: before the stage owner closes, after it, and after the
// connector has shut down.
func (o *Owner) StopSelfTest() error {
	_, err := o.SelfTest.StopAdmission(context.Background(), selftestsvc.StopAdmissionCommand{})
	return err
}

// JoinSelfTest joins the self-test's custody.
func (o *Owner) JoinSelfTest() error {
	_, err := o.SelfTest.JoinCustody(context.Background(), selftestsvc.JoinCustodyCommand{})
	return err
}

// JoinCollectors joins the self-test's collectors.
func (o *Owner) JoinCollectors() error {
	_, err := o.SelfTest.JoinCollectors(context.Background(), selftestsvc.JoinCollectorsCommand{})
	return err
}

// Delivery composes pending edit delivery over this sole mutation owner, which
// the runtime exposes instead of the raw edit methods.
func (o *Owner) Delivery(store delivery.Store) (*delivery.Delivery, error) {
	if o == nil || o.Root == nil {
		return nil, delivery.ErrInvalid
	}
	id := o.Identity()
	return delivery.NewDelivery(delivery.DeliveryDependencies{
		Identity: delivery.Identity{ProfileID: id.ProfileID, OwnerID: id.OwnerID, ComputerID: id.ComputerID},
		Gate:     new(sync.Mutex), ServiceGate: new(sync.Mutex),
		Store: store, Outcomes: Outcomes{Edit: o.Edit, Read: o.Observe}, Clock: cmp.Or(o.Clock(), o.Fallback), NewID: desktop.NewID})
}

// Approval narrows the root's authority lease to the approval the ledger reads.
func Approval[L capability.CurrentOwnerApproval](authority func(context.Context, wire.ComputerAuthorityPublication) (L, error)) func(context.Context, wire.ComputerAuthorityPublication) (capability.CurrentOwnerApproval, error) {
	return func(ctx context.Context, publication wire.ComputerAuthorityPublication) (capability.CurrentOwnerApproval, error) {
		return authority(ctx, publication)
	}
}
