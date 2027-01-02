package document

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/computerfixture"
)

const documentComputer = "00000000-0000-4000-8000-000000000001"

func kept(t *testing.T, folder string) *document.Object {
	t.Helper()
	first, err := document.Default(documentComputer)
	if err != nil {
		t.Fatal(err)
	}
	if folder == "" {
		return first
	}
	value, err := document.Decode([]byte(folder))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := document.Parse(first.With("computer.workspaces", []any{value}))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

const unbound = `{"workspaceId":"00000000-0000-4000-8000-000000000002","root":"/a","label":"A","access":"read","excludedPaths":[]}`

var bound = strings.Replace(unbound, `"excludedPaths":[]`, `"excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"}`, 1)

var (
	errUnavailable = errors.New("unavailable")
	errStatus      = errors.New("status")
)

type selection struct {
	name string
}

// root is what the publication owner of a test is composed over: a Store that
// confirms each approval, the receipt's codec and a claim set.
type root struct {
	repoport.Publications
	identity   authority.PublicationIdentity
	status     repoport.ApprovalStatus
	statusErr  error
	statuses   int
	updates    []authority.Approval
	claimed    []string
	refuse     error // the next claim refusal
	afterClaim func()
}

func (r *root) ReadApprovalStatus(context.Context) (repoport.ApprovalStatus, error) {
	r.statuses++
	return r.status, r.statusErr
}

func (r *root) UpdateApproval(_ context.Context, p repoport.ApprovalParams) error {
	r.status = repoport.ApprovalStatus{
		Revision:        p.Revision + 1,
		Generation:      p.Approval.Generation,
		ApprovalPresent: true,
	}
	r.updates = append(r.updates, p.Approval)
	return nil
}

func (r *root) Now() time.Time {
	return time.Time{}
}

func (r *root) ApprovalDigest(authority.Approval) (string, error) {
	return "digest", nil
}

func (r *root) claim(operation string) error {
	if r.afterClaim != nil {
		defer r.afterClaim()
	}
	if r.refuse != nil {
		err := r.refuse
		r.refuse = nil
		return err
	}
	r.claimed = append(r.claimed, operation)
	return nil
}

// documented is the capability over a real publication owner, and the owner of
// the tasks that its publications ask.
type documented struct {
	// effects is the gate that an admission holds.
	effects sync.Mutex
	*root
	*Capability
	owner     *publicationcap.Capability
	at        time.Time
	facts     []*peerport.DocumentFacts
	approvals []authority.Approval
	served    []string
	fails     error
	noID      error
}

// state is the root's state as a currentness check reads it.
func (d *documented) state(t *testing.T) (state publication.Current) {
	t.Helper()
	if err := d.owner.WithCurrent(t.Context(), func(held publication.Current) error {
		state = held
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return state
}

// stuckRoot is a root whose fence cannot move.
type stuckRoot struct {
	capabilityport.DocumentPublication
}

func (stuckRoot) Withdraw() (uint64, error) {
	return 0, errUnavailable
}

func (d *documented) Carry(_ context.Context, params peerport.CarryParams) (any, error) {
	facts := params.Facts
	approval := params.Approval

	d.facts, d.approvals = append(d.facts, facts), append(d.approvals, approval)
	d.served = append(d.served, d.Served().Kind)
	if d.fails != nil {
		return nil, d.fails
	}
	return &selection{name: fmt.Sprint("task ", len(d.facts))}, nil
}

func newDocumented(t *testing.T) *documented {
	t.Helper()
	d := &documented{
		root: &root{status: repoport.ApprovalStatus{Revision: 7}},
		at:   time.UnixMilli(1000),
	}
	d.identity = authority.PublicationIdentity{
		OwnerID:    "owner-desktop",
		ComputerID: documentComputer,
	}
	owner, err := publicationcap.New(publicationcap.Deps{
		Effects:    &d.effects,
		Projection: &sync.RWMutex{},
		Fence:      &sync.Mutex{},
		State:      &sync.Mutex{},
		Claims:     computerfixture.Builder(func(publicationcap.Gate, func() bool) (func(string) error, error) { return d.claim, nil }),
		Store:      d.root,
		Codec:      d.root,
		Identity:   computerfixture.Identity(func() authority.PublicationIdentity { return d.identity }),
		Clock:      computerfixture.Clock(func() clock.Clock { return d.root }),
		Timers:     systemclock.System{},
		IDs:        computerfixture.IDs(func() (string, error) { return "renewal", nil }),
		Native:     computerfixture.Native(func() bool { return true }),
	})
	if err != nil {
		t.Fatal(err)
	}
	d.owner = owner
	operations := 0
	d.Capability = New(Deps{
		Published: listener(func() {}),
		Root:      owner,
		Gate:      &sync.Mutex{},
		Tasks:     d,
		Now:       func() time.Time { return d.at },
		IDs:       operationIDs(func() (string, error) { operations++; return fmt.Sprint("operation-", operations), d.noID }),
	})
	return d
}

func (d *documented) publish(t *testing.T, saved *document.Object, measured *proof.Controls) (bool, error) {
	t.Helper()
	publisher, err := d.Withdraw(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if d.Served().Kind != settings.ServedNone || d.state(t).Active {
		t.Fatal("a withdrawn approval is still served")
	}
	return publisher.Publish(t.Context(), peerport.PublishParams{
		Saved:    saved,
		Measured: measured,
	})
}

func TestOnlySuccessfulPublicationsAndAmendmentsWakeTheReader(t *testing.T) {
	d := newDocumented(t)
	wakes := 0
	d.dependencies.Published = listener(func() {
		if d.Served().Publication == nil {
			t.Fatal("woke before publication")
		}
		wakes++
	})
	saved := kept(t, bound)
	if done, err := d.publish(t, saved, nil); !done || err != nil || wakes != 1 {
		t.Fatal(done, err, wakes)
	}
	d.fails = errors.New("unavailable")
	if done, err := d.Amend(t.Context(), peerport.AmendParams{
		Saved:    saved,
		Measured: nil,
	}); done || err == nil || wakes != 1 {
		t.Fatal(done, err, wakes)
	}
	d.fails = nil
	if done, err := d.Amend(t.Context(), peerport.AmendParams{
		Saved:    saved,
		Measured: &proof.Controls{ExecutableSHA256: "x"},
	}); !done || err != nil || wakes != 2 {
		t.Fatal(done, err, wakes)
	}
	if done, err := d.publish(t, saved, nil); !done || err != nil || wakes != 3 {
		t.Fatal(done, err, wakes)
	}
}

type operationIDs func() (string, error)

func (f operationIDs) NewID() (string, error) {
	return f()
}

type listener func()

func (f listener) Wake() {
	f()
}
