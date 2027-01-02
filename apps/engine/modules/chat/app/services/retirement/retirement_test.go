package retirement

import (
	"context"
	"sync"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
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

func (p *recordingPublisher) Capture(ctx context.Context, params capabilityport.CaptureHandoffParams) (*handoff.Publication, error) {
	p.calls++
	if p.fail != nil {
		return nil, p.fail
	}
	out := &handoff.Publication{
		Binding:   params.Binding,
		HandoffID: params.HandoffID,
	}
	err := params.Origin.WithRetirement(ctx, func(r *journal.RetirementReceipt) error {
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

type recordingDrain struct {
	*retirementCells
	t       *testing.T
	service *Service
}

func (d *recordingDrain) Retire(context.Context) (repoport.CleanRetirement, error) {
	d.freezes++
	if !d.service.attempted || !d.gate.inside {
		d.t.Fatal("froze before the claim or outside the gate")
	}
	if d.freeze != nil {
		return nil, d.freeze
	}
	return &fixtureOrigin{receipt: receipt(binding())}, nil
}

func (d *recordingDrain) Handoff() error {
	d.releases++
	if !d.gate.inside {
		d.t.Fatal("released outside the gate")
	}
	return d.release
}

func (c *retirementCells) retirement(t *testing.T, owner capabilityport.HandoffPublisher) *Service {
	t.Helper()
	drain := &recordingDrain{
		retirementCells: c,
		t:               t,
	}
	drain.service = New(Deps{
		Gate:    &c.gate,
		Owner:   owner,
		Binding: binding(),
		Drain:   drain,
	})
	return drain.service
}

type fixtureOrigin struct {
	receipt journal.RetirementReceipt
}

func (o *fixtureOrigin) WithRetirement(_ context.Context, f func(*journal.RetirementReceipt) error) error {
	r := o.receipt
	r.Write = journal.CopyRetirement(r.Write)
	return f(&r)
}
