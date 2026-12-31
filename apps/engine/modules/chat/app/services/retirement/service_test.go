package retirement

import (
	"context"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// recordingPublisher answers as the handoff owner does and counts what reached
// its store: one publication for each accepted Capture and Acknowledge.
type recordingPublisher struct {
	calls        int
	fail         error
	acknowledged []handoff.ACK
}

func (p *recordingPublisher) Capture(ctx context.Context, b handoff.Binding, id string, origin repo.CleanRetirement) (*handoff.Publication, error) {
	p.calls++
	if p.fail != nil {
		return nil, p.fail
	}
	out := &handoff.Publication{Binding: b, HandoffID: id}
	err := origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
		out.ReceiptDigest = r.PublicationDigest
		return nil
	})
	return out, err
}

func (p *recordingPublisher) Acknowledge(_ context.Context, ack handoff.ACK) ([32]byte, error) {
	// The owner publishes one ACK of a publication and refuses a replay.
	if len(p.acknowledged) != 0 {
		return [32]byte{}, domain.ErrHandoffRefused
	}
	p.calls++
	p.acknowledged = append(p.acknowledged, ack)
	if p.fail != nil {
		return [32]byte{}, p.fail
	}
	return ackDigest, nil
}

var ackDigest = [32]byte{3}

// retirementCells is the lifetime a Retirement runs in.
type retirementCells struct {
	gate     trackingGate
	freezes  int
	releases int
	freeze   error
	release  error
}

// Use this gate to see whether a step runs under it.
type trackingGate struct {
	sync.Mutex
	inside bool
}

func (g *trackingGate) Lock() { g.Mutex.Lock(); g.inside = true }

func (g *trackingGate) Unlock() { g.inside = false; g.Mutex.Unlock() }

func (c *retirementCells) retirement(t *testing.T, owner capability.HandoffPublisher) *Service {
	t.Helper()
	var retirement *Service
	retirement = New(Deps{Gate: &c.gate, Owner: owner, Binding: binding(),
		Freeze: func(context.Context) (repo.CleanRetirement, error) {
			c.freezes++
			if !retirement.attempted || !c.gate.inside {
				t.Fatal("froze before the claim or outside the gate")
			}
			if c.freeze != nil {
				return nil, c.freeze
			}
			return &fixtureOrigin{receipt: receipt(binding())}, nil
		},
		Release: func() error {
			c.releases++
			if !c.gate.inside {
				t.Fatal("released outside the gate")
			}
			return c.release
		},
	})
	return retirement
}

type fixtureOrigin struct{ receipt journal.RetirementReceipt }

func (o *fixtureOrigin) WithRetirement(_ context.Context, f func(*journal.RetirementReceipt) error) error {
	r := o.receipt
	r.Write = journal.CopyRetirement(r.Write)
	return f(&r)
}

func binding() handoff.Binding {
	return handoff.Binding{ProfileID: "profile", BackendGeneration: "generation-1", BuildID: "build", HostLifetimeID: "host-1", ChildLaunchID: "child-1", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
}

func receipt(b handoff.Binding) journal.RetirementReceipt {
	return journal.RetirementReceipt{Write: journal.RetirementWrite{Scope: journal.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration}, Root: b.ChatRoot, PreviousRevision: 0, Revision: 1, Turns: []journal.RetirementTurn{}}, PublicationDigest: [32]byte{7}}
}
