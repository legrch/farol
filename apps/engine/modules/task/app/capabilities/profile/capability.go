// Package profile owns Task's backend lifetime: one journal owner per Task ID,
// the original lazy provider clients, the handed off turns, the dispatch recheck and
// the ordered close. It composes existing owners and holds no lifecycle engine,
// admission epoch producer, account qualification, reconnect or recovery policy.
package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	maxRoutes = 4096
	maxTasks  = 1024
)

// Deps are the lifetime's ports and the trusted identity it serves.
type Deps struct {
	OwnerID           string
	ProfileID         string
	BackendGeneration string
	// Bound reports that composition still joins this owner, backend and Chat.
	Bound   func() bool
	Journal capabilityport.ProfileJournal
	Clients clientport.ProfileClients
	// Gate serializes retained state. Production supplies a mutex.
	Gate   gate.Gate
	Closed clientport.ProfileFlag
	// Turns composes each turn over a client of the lifetime.
	Turns capabilityport.HandoffTurns
	// NewFlag returns a fresh atomic flag for one handoff operation.
	NewFlag func() clientport.ProfileFlag
	// Missing reports an absent port, a typed nil included.
	Missing func(any) bool
}

// Capability retains what one lifetime serves. Retained state is written only
// while holding the gate, and the gate is never held across authority, clock,
// verifier, parent or provider calls.
type Capability struct {
	d         Deps
	tasks     map[string]*owned
	clients   map[clientport.ProfileClient]registration
	routes    []capabilityport.SelectedJournal
	closeDone chan struct{}
	closeErr  error
	// unclosed keeps the failed closes of clients that were never registered,
	// for Close to report with the others.
	unclosed []error
	// callers are the checks of the handoff operations in flight, turnstile lets
	// one of their changes in at a time, and observer is their one reading client.
	callers   map[string]capabilityport.HandoffCaller
	turnstile chan struct{}
	// evidence holds the one read of a turn's evidence in flight.
	evidence chan struct{}
	observer *bound
}

var _ capabilityport.Profile = (*Capability)(nil)

type owned struct {
	owner     capabilityport.ProfileOwner
	selection clientport.ProfileSelection
	turns     map[task.CurrentBinding]turn
	served    *served
}

// served is what a lifetime keeps for one such task beside its owner.
type served struct {
	// operation is the effect in flight, empty between effects.
	operation string
	// sent says a write of it passed its last check: what follows records what
	// was sent, and only the grant is asked for that.
	sent clientport.ProfileFlag
	// The effect client is pinned to one exact run.
	active *bound
	// spent is the latest epoch of a turn that was forgotten.
	spent uint64
	// ended is the last turn whose end a closed client was told. The journal may
	// lack that report, and Codex may list the turn as running for a while.
	ended task.Reference
}

type turn struct {
	route     capabilityport.SelectedJournal
	authority authority
}

// New is inert: it opens no journal and no client. Without the turns or the flags
// there is no lifetime.
func New(d Deps) (*Capability, error) {
	if d.Turns == nil || d.NewFlag == nil {
		return nil, domain.ErrUnavailable
	}
	return &Capability{
		d:         d,
		tasks:     make(map[string]*owned),
		clients:   make(map[clientport.ProfileClient]registration),
		closeDone: make(chan struct{}),
		callers:   make(map[string]capabilityport.HandoffCaller),
		turnstile: make(chan struct{}, 1),
		evidence:  make(chan struct{}, 1),
	}, nil
}

// own reports that a publication of this origin belongs to this lifetime.
func (c *Capability) own(origin codex.ProfileOrigin) bool {
	return origin != (codex.ProfileOrigin{}) && origin == codex.ProfileOrigin{
		ProfileID:         c.d.ProfileID,
		BackendGeneration: c.d.BackendGeneration,
		OwnerID:           c.d.OwnerID,
	}
}

func (c *Capability) available(ctx context.Context) error {
	if c == nil || ctx == nil || ctx.Err() != nil {
		return domain.ErrUnavailable
	}
	if c.d.Closed.Load() {
		return domain.ErrUnavailable
	}
	return nil
}

// seal takes a private copy before any wait on the lifetime gate. A caller
// changing its publication cannot change a client or a pending effect.
func (c *Capability) seal(ctx context.Context, in *capabilityport.HandoffScope) error {
	if err := c.available(ctx); err != nil {
		return err
	}
	b, g := in.Turn, in.Grant
	admission := task.AdmissionBinding(b)
	if g == nil || !admission.Valid() || c.d.Missing(g.Selection) || c.d.Missing(g.Authority) {
		return domain.ErrInvalid
	}
	grant := *g
	in.Grant = &grant
	binding := grant.Selection.Binding()
	if !c.own(grant.Origin) || b.OwnerID != c.d.OwnerID || !binding.Valid() || binding.Provider != task.Codex || binding.ProfileID != c.d.ProfileID || !c.d.Bound() {
		return domain.ErrIdentity
	}
	if !grant.See || c.d.Clients == nil || c.d.Journal == nil || c.d.Journal.Unreadable() {
		return domain.ErrUnavailable
	}
	return nil
}
