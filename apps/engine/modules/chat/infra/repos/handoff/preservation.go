package handoff

import (
	"context"
	"crypto/sha256"
	"time"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

// PreservationInspection contains copied scalar/stage metadata for the complete
// canonical handoff chain, including nonempty recorded retirements. An empty
// chain has no persisted scope binding; the enclosing owner must independently
// bind its lifecycle. Stored stages never prove original drain/terminal custody,
// clean retirement, a live origin or permission to consume/open a successor.
type PreservationInspection struct {
	Scope                journal.Scope
	ParentRoot, ChatRoot journal.Root
	HeadDigest           [32]byte
	HeadStage            handoff.Stage
	Stages               []ClosedInspectionStage
	// EmptyHead is copied canonical history for existing empty-recovery policy.
	// It supplies no live origin and never crosses serialized diagnostics.
	EmptyHead *repo.HandoffHead `json:"-"`
}

type PreservationLease struct {
	lifetime *ClosedLease
	value    PreservationInspection
	ctx      context.Context
}

func AcquirePreservationInspection(ctx context.Context, roots Roots, scope journal.Scope) (*PreservationLease, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	until, bounded := ctx.Deadline()
	if !bounded || until.IsZero() || !opaque.Valid(roots.ProfileID) || !opaque.Valid(scope.BackendGeneration) || scope.ProfileID != roots.ProfileID {
		return nil, fail(Invalid, false)
	}
	bound := preservationContext{Context: ctx, until: until}
	if bound.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	return acquirePreservationInspection(bound, roots, scope)
}

func (l *PreservationLease) Observation() (PreservationInspection, error) {
	if l == nil || l.lifetime == nil || l.ctx == nil {
		return PreservationInspection{}, fail(Unavailable, false)
	}
	l.lifetime.mu.Lock()
	defer l.lifetime.mu.Unlock()
	if l.lifetime.closed || l.lifetime.failure != nil {
		return PreservationInspection{}, fail(Unavailable, false)
	}
	if l.ctx.Err() != nil {
		l.lifetime.failure = fail(Cancelled, false)
		return PreservationInspection{}, l.lifetime.failure
	}
	v := l.value
	v.Stages = append([]ClosedInspectionStage(nil), v.Stages...)
	v.EmptyHead = copyClosedInspectionHead(v.EmptyHead)
	return v, nil
}

func (l *PreservationLease) Verify() error {
	if l == nil || l.lifetime == nil || l.ctx == nil {
		return fail(Unavailable, false)
	}
	// The bounded preservation owner checks its original context after the
	// final filesystem call, under the same mutex that poisons the lease.
	l.lifetime.mu.Lock()
	defer l.lifetime.mu.Unlock()
	if l.lifetime.closed {
		return fail(Unavailable, false)
	}
	if l.lifetime.failure != nil {
		return l.lifetime.failure
	}
	if l.ctx.Err() != nil {
		l.lifetime.failure = fail(Cancelled, false)
	} else {
		l.lifetime.failure = l.lifetime.verify()
		if l.lifetime.failure == nil && l.ctx.Err() != nil {
			l.lifetime.failure = fail(Cancelled, false)
		}
	}
	return l.lifetime.failure
}

func (l *PreservationLease) Close() error {
	if l == nil || l.lifetime == nil {
		return nil
	}
	return l.lifetime.Close()
}

// Use the original complete canonical storage scanner through the existing
// no-write/no-poison facade. Do not reimplement transitions, weaken a writer or
// infer authority from the full nonempty retirement data it validates.
func preservationChainScan(ctx context.Context, roots Roots, read func(context.Context, int) ([]byte, bool, error)) (closedInspectionChain, error) {
	s := &owner{roots: roots, disk: closedInspectionReader{readRecord: read}}
	stages := make([]ClosedInspectionStage, 0)
	head, _, _, err := s.scanEach(ctx, func(r handoff.Record) error {
		raw, err := s.encode(r)
		if err != nil {
			return err
		}
		stages = append(stages, ClosedInspectionStage{Index: len(stages) + 1, Stage: r.Stage, Digest: sha256.Sum256(raw)})
		return nil
	})
	if err != nil || head == nil {
		return closedInspectionChain{}, fail(Refused, false)
	}
	return closedInspectionChain{head: head, stages: stages}, nil
}

func preservationValue(roots Roots, scope journal.Scope, chain closedInspectionChain) (PreservationInspection, error) {
	if chain.head == nil {
		return PreservationInspection{}, fail(Refused, false)
	}
	v := PreservationInspection{Scope: scope, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity, HeadDigest: chain.head.Digest, Stages: append([]ClosedInspectionStage(nil), chain.stages...)}
	r := chain.head.Record
	if r == nil {
		if len(chain.stages) != 0 || chain.head.Digest != ([32]byte{}) {
			return PreservationInspection{}, fail(Refused, false)
		}
		return v, nil
	}
	binding := r.Publication.Binding
	current := journal.Scope{ProfileID: binding.ProfileID, BackendGeneration: binding.BackendGeneration}
	if r.Stage == handoff.Consumed && r.Consumption != nil {
		current = r.Consumption.Next
	}
	if current != scope {
		return PreservationInspection{}, fail(Refused, false)
	}
	v.HeadStage = r.Stage
	if chain.head.EmptyRetirementChain {
		v.EmptyHead = copyClosedInspectionHead(chain.head)
	}
	return v, nil
}

type preservationContext struct {
	context.Context
	until time.Time
}

func (c preservationContext) Deadline() (time.Time, bool) { return c.until, true }
func (c preservationContext) Err() error {
	if err := c.Context.Err(); err != nil {
		return err
	}
	if !time.Now().Before(c.until) {
		return context.DeadlineExceeded
	}
	return nil
}
