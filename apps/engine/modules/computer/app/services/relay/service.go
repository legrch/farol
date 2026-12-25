// Package relay owns the Chat to Computer relay of one backend lifetime: the
// table of relay calls and of the turns that made them, the attachment of a
// live Chat turn to the Computer, one read or mutation per call, and the return
// of its receipt. It is the tables' only writer.
//
// Locks. The table gate is held only for table changes, never across Chat, the
// Store, the root or native work. An attachment holds the root's effects gate
// from its first refusal to its activation, so publication, admission and
// retirement cannot cross it; inside it the root state gate is held only to
// read the published record.
package relay

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Gate is one non-recursive lock.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are the Service's ports. Table is the Service's own gate;
// Effects and State are the root's gates, Root its publication state and Claim
// its one claim set. Identity and Clock are read when used. Narrow is the
// read grant of a published approval over the named workspaces. Same compares
// the admitted participant with the derived one. Invalid builds the refusal of a mutation
// request. Routes selects the route of one attachment. Mutations is empty
// unless composition selected a write owner.
type Dependencies struct {
	Table          Gate
	Effects, State Gate
	Root           capability.RelayRoot
	Claim          func(string) error
	Store          repo.RelayStore
	Identity       func() repo.PublicationIdentity
	Clock          func() port.Clock
	Narrow         func(authority.Approval, []string, func(string) bool, func() error) (authority.Policy, error)
	Same           func(any, any) bool
	NewID          func() (string, error)
	ValidID        func(string) bool
	Unavailable    func() error
	Invalid        func() error
	Chat           peer.RelayChat
	Routes         capability.RelayRoutes
	Mutations      capability.RelayMutations
}

// Service is the relay owner.
type Service struct {
	deps Dependencies
	// Guarded by deps.Table. Entries are never removed: a settled call keeps its
	// key and a failed one keeps its turn closed for this lifetime.
	calls map[key]*record
	turns map[peer.RelayConversation]*turn
}

type key struct{ handle, call string }

// record is one relay call. Its identity is reserved before any effect.
type record struct {
	operation   capability.RelayOperation
	receipt     capability.RelayReceipt
	correlation peer.RelayCorrelation
	call        peer.RelayCall
	attempted   bool
	settled     bool
}

// turn is the chain of calls of one conversation handle.
type turn struct {
	binding peer.IntentBinding
	route   capability.RelayRoute
	last    *record
}

// ErrDependencies reports a Service constructed without a required port.
var ErrDependencies = errors.New("relay: missing dependency")

// New returns an owner with empty tables.
func New(d Dependencies) (*Service, error) {
	if d.Table == nil || d.Effects == nil || d.State == nil || d.Root == nil || d.Claim == nil || d.Store == nil || d.Identity == nil ||
		d.Clock == nil || d.Narrow == nil || d.Same == nil || d.NewID == nil || d.ValidID == nil || d.Unavailable == nil || d.Invalid == nil ||
		d.Chat == nil || d.Routes == nil {
		return nil, ErrDependencies
	}
	return &Service{deps: d, calls: make(map[key]*record), turns: make(map[peer.RelayConversation]*turn)}, nil
}

// writable reports whether composition selected every write owner.
func (s *Service) writable() bool {
	m := s.deps.Mutations
	return m.Repository != nil && m.Native != nil && m.Digester != nil
}

// identify selects the live turn of handle, its correlation and a fresh receipt
// identity, in that order and before anything is reserved.
func (s *Service) identify(ctx context.Context, handle string) (peer.RelayTurn, peer.RelayCorrelation, string, error) {
	selected, err := s.deps.Chat.Select(handle)
	if err != nil {
		return nil, nil, "", err
	}
	correlation, err := selected.Correlate(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	id, err := s.deps.NewID()
	if err != nil {
		return nil, nil, "", err
	}
	return selected, correlation, id, nil
}

// reserve takes both identities of one call before any effect: the call key,
// once, and the turn's place in its chain. A turn takes its next call only
// after the previous one settled, so a failed or unknown call closes the chain.
// An attempted return or an observed cleared owner is not the original known
// receipt. It returns the route the chain selected, nil for its first call.
func (s *Service) reserve(selected peer.RelayTurn, handle, call string) (*record, *turn, capability.RelayRoute, error) {
	// Keyed by the actual opaque handle, never a task ID supplied by a caller.
	conversation, binding := selected.Conversation(), selected.Binding()
	entry := &record{}
	s.deps.Table.Lock()
	defer s.deps.Table.Unlock()
	id := key{handle, call}
	if _, exists := s.calls[id]; exists {
		return nil, nil, nil, s.deps.Unavailable()
	}
	chain := s.turns[conversation]
	if chain != nil && (chain.binding != binding || chain.last == nil || !chain.last.settled) {
		return nil, nil, nil, s.deps.Unavailable()
	}
	if chain == nil {
		chain = &turn{binding: binding}
		s.turns[conversation] = chain
	}
	s.calls[id], chain.last = entry, entry
	return entry, chain, chain.route, nil
}
