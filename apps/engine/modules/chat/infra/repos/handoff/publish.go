package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// preparation is one provisional Terminated step of its owner.
type preparation struct {
	owner    *holder
	index    int
	expected [32]byte
	record   handoff.Record
	raw      []byte
	// prefix is the digest of the records the step was prepared on.
	prefix  [32]byte
	held    staged
	settled bool
}

var _ repoport.HandoffPreparation = (*preparation)(nil)

// after is the head of record r, encoded as raw, following head.
func after(head *handoff.Head, r handoff.Record, raw []byte) *handoff.Head {
	return &handoff.Head{
		Record:               &r,
		Digest:               sha256.Sum256(raw),
		EmptyRetirementChain: (head.Record == nil || head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0,
	}
}
func (r *Repo) PublishHandoff(ctx context.Context, p repoport.HandoffParams) (*handoff.Head, error) {
	if r == nil || r.owner == nil {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	p.Record = handoff.CopyRecord(p.Record)
	raw, err := s.encode(p.Record)
	if err != nil || !s.bound(p.Record) {
		return nil, fail(Invalid, false)
	}
	h, index, history, err := s.scan(ctx)
	if err != nil {
		return nil, err
	}
	// A Terminated stage is complete only through Prepare and Finalize.
	if h.Digest != p.PriorDigest || !s.follows(h, history, p.Record) || index > maxSteps || p.Record.Stage == handoff.Terminated {
		return nil, fail(Refused, false)
	}
	if ctx.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	if s.disk.append(ctx, index, raw) != nil {
		return nil, s.uncertain()
	}
	visible, present, err := s.disk.read(ctx, index)
	if err != nil || !present || !bytes.Equal(visible, raw) || ctx.Err() != nil {
		return nil, s.uncertain()
	}
	return after(h, p.Record, raw), nil
}

// PrepareHandoff writes a Terminated step's attempt and keeps it open; its commit is
// written only by Finalize. Until then the repository's own reads, like every
// other reader, refuse the step as UNKNOWN.
func (r *Repo) PrepareHandoff(ctx context.Context, p repoport.HandoffParams) (repoport.HandoffPreparation, error) {
	if r == nil || r.owner == nil {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	p.Record = handoff.CopyRecord(p.Record)
	raw, err := s.encode(p.Record)
	if err != nil || !s.bound(p.Record) || p.Record.Stage != handoff.Terminated {
		return nil, fail(Invalid, false)
	}
	prefix, read := digested(s.disk.read)
	h, index, history, err := s.scanFrom(ctx, read, nil)
	if err != nil {
		return nil, err
	}
	if h.Digest != p.PriorDigest || !s.follows(h, history, p.Record) || index > maxSteps {
		return nil, fail(Refused, false)
	}
	if ctx.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	held, err := s.disk.prepare(ctx, index, raw)
	if err != nil {
		return nil, s.uncertain()
	}
	s.provisional = &preparation{
		owner:    s,
		index:    index,
		expected: p.PriorDigest,
		record:   p.Record,
		raw:      raw,
		prefix:   prefix(),
		held:     held,
	}
	return s.provisional, nil
}

// digested wraps a step reader. sum is the digest of every record read so far,
// in order: a head digest alone binds only its own cycle, not older ones.
func digested(read func(context.Context, int) ([]byte, bool, error)) (sum func() [32]byte, _ func(context.Context, int) ([]byte, bool, error)) {
	chain := sha256.New()
	return func() [32]byte { return [32]byte(chain.Sum(nil)) }, func(ctx context.Context, index int) ([]byte, bool, error) {
		raw, present, err := read(ctx, index)
		if present {
			step := sha256.Sum256(raw)
			chain.Write(step[:])
		}
		return raw, present, err
	}
}

// Finalize re-verifies the held attempt and requires the whole prefix under it
// to be the very records it was prepared on, with the same checks as Publish, then writes its commit and reads the pair back. A
// commit can stay visible after a failed final sync: the caller is still told
// UNKNOWN and never retries, and a complete matching pair proves only that the
// host had confirmed the reply.
func (p *preparation) Finalize(ctx context.Context) (*handoff.Head, error) {
	if ctx == nil {
		return nil, fail(Invalid, false)
	}
	s := p.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.poisoned || s.closed {
		return nil, fail(Unknown, true)
	}
	if p.settled {
		return nil, fail(Invalid, false)
	}
	p.settled = true
	prefix, read := digested(func(ctx context.Context, index int) ([]byte, bool, error) {
		if index == p.index {
			return nil, false, p.held.verify(ctx)
		}
		return s.disk.read(ctx, index)
	})
	head, index, history, err := s.scanFrom(ctx, read, nil)
	if err != nil {
		return nil, errors.Join(err, p.release())
	}
	if index != p.index || prefix() != p.prefix || head.Digest != p.expected || !s.follows(head, history, p.record) || p.held.commit(ctx) != nil {
		return nil, errors.Join(s.uncertain(), p.release())
	}
	visible, present, err := s.disk.read(ctx, p.index)
	if err != nil || !present || !bytes.Equal(visible, p.raw) || ctx.Err() != nil {
		return nil, errors.Join(s.uncertain(), p.release())
	}
	if p.release() != nil {
		return nil, s.uncertain()
	}
	return after(head, p.record, p.raw), nil
}

// Abandon leaves the step without its commit and writes the unknown fence.
func (p *preparation) Abandon(ctx context.Context) error {
	if ctx == nil {
		return fail(Invalid, false)
	}
	s := p.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fail(Unknown, true)
	}
	if p.settled {
		return fail(Invalid, false)
	}
	p.settled = true
	if !s.poisoned {
		s.poisoned = true
		s.fenceErr = s.disk.poison()
	}
	return errors.Join(s.fenceErr, p.release())
}

// release closes the held attempt once.
func (p *preparation) release() error {
	if p.owner.provisional != p {
		return nil
	}
	p.owner.provisional = nil
	if p.held.release() != nil {
		return fail(Unknown, true)
	}
	return nil
}
