package settings

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Choices is immutable once published. The grant and the evidence come from
// the same document, even when a check leaves the Computer generation alone.
// A writer pauses a changing projection before save or adoption and restores
// the adopted choices when it releases the turn.
type Choices struct {
	owner      string
	computer   string
	generation uint64
	grant      claude.Grant
	proven     map[string]bool
}

// ClaudePointer is a fresh atomic pointer supplied by composition.
type ClaudePointer interface {
	Load() *Choices
	CompareAndSwap(*Choices, *Choices) bool
	Store(*Choices)
}

// Claude binds the launch owner to the protected Store and a fresh pointer.
type Claude struct {
	owner string
	store capabilityport.OwnerApprovals
	value ClaudePointer
}

func NewClaude(owner string, store capabilityport.OwnerApprovals, value ClaudePointer) Claude {
	return Claude{
		owner: owner,
		store: store,
		value: value,
	}
}

var _ capabilityport.ApprovalProjection = (*Capability)(nil)

// Project runs inside a Store callback, including while a writer holds the turn.
func (s *Capability) Project(raw authority.Approval) *authority.Approval {
	if s.deps.Claude.value == nil || s.deps.Claude.store == nil {
		return nil
	}
	held := s.deps.Claude.value.Load()
	if held == nil || held == retiredClaude || held.owner != raw.OwnerID ||
		held.computer != raw.ComputerID || held.generation != raw.Generation {
		return nil
	}
	narrowed, ok := claude.Approve(held.grant, raw, held.proven)
	if !ok {
		return nil
	}
	return &narrowed
}

func (s *Capability) choices(d *document.Object) *Choices {
	if d == nil || s.deps.Claude.owner == "" || s.deps.Claude.store == nil || s.deps.Claude.value == nil {
		return nil
	}
	grant := settings.Claude(d)
	if !grant.Enabled || !grant.Valid() {
		return nil
	}
	state, ok := settings.Shown(d)
	if !ok {
		return nil
	}
	return &Choices{
		owner:      s.deps.Claude.owner,
		computer:   state.Computer.ComputerID,
		generation: state.Computer.Generation,
		grant:      grant,
		proven:     claude.Sandboxed(state.Computer, state.Step, s.deps.BuildID),
	}
}

func (a *Choices) same(b *Choices) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.owner != b.owner || a.computer != b.computer || a.generation != b.generation ||
		a.grant.Generation != b.grant.Generation || !a.grant.Same(b.grant) || len(a.proven) != len(b.proven) {
		return false
	}
	for id := range a.proven {
		if !b.proven[id] {
			return false
		}
	}
	return true
}

// Retirement can interrupt a writer waiting for the Store. Its empty value
// wins every race with a publication, including one that started from nil.
var retiredClaude = &Choices{}

// A lost writer or retiring runtime must refuse new reads immediately, even
// while an earlier callback holds the Store. No writer can replace this marker.
func (s *Capability) retireClaude() {
	if value := s.deps.Claude.value; value != nil && value.Load() != retiredClaude {
		value.Store(retiredClaude)
		s.signalClaude()
	}
}

// replaceClaude runs under the turn. The Store callback only exchanges
// immutable pointers. It never takes a Settings lock. True reports an exchange.
func (s *Capability) replaceClaude(ctx context.Context, next *Choices) bool {
	local := s.deps.Claude
	if local.value == nil || local.store == nil {
		return false
	}
	previous := local.value.Load()
	if previous == retiredClaude {
		return false
	}
	if previous.same(next) {
		return false
	}
	changed := false
	err := local.store.WithOwnerApproval(context.WithoutCancel(ctx), func(repoport.ApprovalStatus, *authority.Approval) error {
		changed = local.value.CompareAndSwap(previous, next)
		return nil
	})
	if err != nil || !changed {
		s.retireClaude()
		return false
	}
	return true
}

// refreshClaude publishes only an adopted document. When a submitted write
// has no readback, Settings holds the old document solely for display.
func (s *Capability) refreshClaude(ctx context.Context) {
	if !s.claudeReady || s.deps.Claude.value == nil {
		return
	}
	s.mu.Lock()
	held := s.held
	if s.unread {
		held = nil
	}
	retired := s.fenced || s.quiet || s.stopped
	s.mu.Unlock()
	if retired {
		s.retireClaude()
		return
	}
	// Turning off a paused grant changes the saved choice even when
	// both projections are empty. The follower needs the new generation.
	var generation uint64
	if held != nil {
		generation = settings.Claude(held).Generation
	}
	next := s.choices(held)
	changed := s.replaceClaude(ctx, next)
	if changed || generation != s.claudeGeneration {
		s.claudeGeneration = generation
		s.signalClaude()
	}
}

// pauseClaude waits out every reader of the old approval before withdrawal
// or save. The caller holds the turn through readback and adoption.
func (s *Capability) pauseClaude(ctx context.Context, candidate *document.Object) {
	local := s.deps.Claude
	if !s.claudeReady || local.value == nil || local.store == nil {
		return
	}
	current := local.value.Load()
	if current == retiredClaude || current.same(s.choices(candidate)) {
		return
	}
	if s.replaceClaude(ctx, nil) {
		s.signalClaude()
	}
}

// A cancelled reader can give up its place. An admitted writer keeps the
// turn through adoption so the next reader sees the final projection.
func (s *Capability) enter(ctx context.Context) (leave func()) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return nil
	}
	return func() {
		s.refreshClaude(ctx)
		s.turn.Unlock()
	}
}
