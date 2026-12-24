// Package handoff persists Chat-owned retirement evidence, never journal recovery.
package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/pkg/profile"
)

// Normal boot's entire lifecycle journal is bounded to 1 MiB. A known native
// retirement's Write is a subset of that snapshot. Reserve metadata separately
// so a captured receipt cannot outgrow the codec at ACK, terminal or Consume.
// At most 26 IDs of 120 UTF-8 bytes (6 JSON bytes per input byte), eight roots,
// five digests and fixed keys/scalars fit below the 32 KiB reserve. Keep the
// maximum-metadata regression aligned when the persisted schema changes.
const maxRetirementBytes = 1024 * 1024
const maxMetadataBytes = 32 * 1024
const maxBytes = maxRetirementBytes + maxMetadataBytes
const maxSteps = 1024

type Root struct {
	Path     string
	Identity journal.Root
}

// Roots comes from trusted boot qualification. Chat is the fixed existing
// "chat" child of Parent. Native storage never creates or replaces a directory.
type Roots struct {
	ProfileID    string
	Parent, Chat Root
	// Rules judge every record the store reads or writes. Opening refuses
	// roots without them.
	Rules capability.HandoffRules
}

// RootsOf maps a qualified profile and its Chat directory: the profile root is
// the parent, and both directories have the owner that was qualified for Chat.
func RootsOf(binding profile.Binding, chat profile.Root, rules capability.HandoffRules) Roots {
	return Roots{
		Rules:     rules,
		ProfileID: binding.ProfileID,
		Parent:    Root{Path: binding.Root, Identity: journal.Root{Device: binding.Device, Inode: binding.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      Root{Path: chat.Path, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}

type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid     Code = "CHAT_HANDOFF_STORE_INVALID"
	Refused     Code = "CHAT_HANDOFF_STORE_REFUSED"
	Unknown     Code = "CHAT_HANDOFF_STORE_UNKNOWN"
	Unavailable Code = "CHAT_HANDOFF_STORE_UNAVAILABLE"
	Cancelled   Code = "CHAT_HANDOFF_STORE_CANCELLED"
)

type Failure struct {
	Code           Code
	OutcomeUnknown bool
}

func (f *Failure) Error() string      { return string(f.Code) }
func (f *Failure) Unwrap() error      { return f.Code }
func fail(c Code, unknown bool) error { return &Failure{Code: c, OutcomeUnknown: unknown} }

// storage is private for CPU-only failure fixtures. No public injectable native
// constructor exists. Attempt/commit files are immutable and never removed.
type storage interface {
	read(context.Context, int) ([]byte, bool, error)
	append(context.Context, int, []byte) error
	// prepare durably creates and verifies only the attempt of one step.
	prepare(context.Context, int, []byte) (staged, error)
	close() error
	poison() error
}

// staged is an attempt without its commit, held through its original
// descriptor until release.
type staged interface {
	// verify requires the attempt to be still the held, unchanged file with
	// exactly the prepared bytes, and nothing after it.
	verify(context.Context) error
	commit(context.Context) error
	release() error
}
type Repository struct{ owner *owner }
type owner struct {
	mu               sync.Mutex
	policyGuard      sync.Mutex
	roots            Roots
	disk             storage
	poisoned, closed bool
	closeErr         error
	fenceErr         error
	// provisional is the unsettled step, so that Close releases it.
	provisional *preparation
}

// preparation is one provisional Terminated step of its owner.
type preparation struct {
	owner    *owner
	index    int
	expected [32]byte
	record   handoff.Record
	raw      []byte
	// prefix is the digest of the records the step was prepared on.
	prefix  [32]byte
	held    staged
	settled bool
}

var _ repo.HandoffStore = (*Repository)(nil)
var _ repo.HandoffPreparation = (*preparation)(nil)
var _ repo.HandoffHistoryStore = (*Repository)(nil)

func New(ctx context.Context, roots Roots) (*Repository, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	d, err := openDisk(ctx, roots)
	if err != nil {
		return nil, err
	}
	return &Repository{owner: &owner{roots: roots, disk: d}}, nil
}
func (s *owner) encode(r handoff.Record) ([]byte, error) {
	if s.roots.Rules.Validate(r) != nil {
		return nil, fail(Invalid, false)
	}
	retirement, err := json.Marshal(r.Receipt.Write)
	if err != nil || len(retirement) > maxRetirementBytes {
		return nil, fail(Invalid, false)
	}
	raw, err := json.Marshal(r)
	if err != nil || len(raw) > maxBytes {
		return nil, fail(Invalid, false)
	}
	return raw, nil
}
func (s *owner) decode(raw []byte) (handoff.Record, error) {
	if len(raw) == 0 || len(raw) > maxBytes || !utf8.Valid(raw) || !boundedDepth(raw) {
		return handoff.Record{}, fail(Invalid, false)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var r handoff.Record
	if dec.Decode(&r) != nil || dec.Decode(new(any)) != io.EOF {
		return r, fail(Invalid, false)
	}
	canonical, err := s.encode(r)
	if err != nil || !bytes.Equal(raw, canonical) {
		return r, fail(Invalid, false)
	}
	return r, nil
}
func (s *owner) check(ctx context.Context) error {
	if ctx == nil {
		return fail(Invalid, false)
	}
	if s.poisoned {
		return fail(Unknown, true)
	}
	if s.closed {
		return fail(Unavailable, s.closeErr != nil)
	}
	if ctx.Err() != nil {
		return fail(Cancelled, false)
	}
	return nil
}
func (s *owner) uncertain() error {
	if !s.poisoned {
		s.poisoned = true
		s.fenceErr = s.disk.poison()
	}
	return fail(Unknown, true)
}
func (s *owner) bound(r handoff.Record) bool {
	b := r.Publication.Binding
	return b.ProfileID == s.roots.ProfileID && b.ParentRoot == s.roots.Parent.Identity && b.ChatRoot == s.roots.Chat.Identity
}
func (s *owner) scan(ctx context.Context) (*repo.HandoffHead, int, []handoff.Record, error) {
	return s.scanEach(ctx, nil)
}

// scanEach shares the exact Load/Publish fences with read-only projections.
// The visitor sees validated records, but its output cannot be exposed until
// the complete chain, including the first missing step's inventory, is known.
func (s *owner) scanEach(ctx context.Context, visit func(handoff.Record) error) (*repo.HandoffHead, int, []handoff.Record, error) {
	return s.scanFrom(ctx, s.disk.read, visit)
}

// scanFrom is scanEach over the given step reader.
func (s *owner) scanFrom(ctx context.Context, read func(context.Context, int) ([]byte, bool, error), visit func(handoff.Record) error) (*repo.HandoffHead, int, []handoff.Record, error) {
	head := &repo.HandoffHead{}
	history := []handoff.Record{}
	for index := 1; index <= maxSteps+1; index++ {
		raw, present, err := read(ctx, index)
		if err != nil || ctx.Err() != nil {
			return nil, 0, nil, s.uncertain()
		}
		if !present {
			return head, index, history, nil
		}
		if index > maxSteps {
			return nil, 0, nil, s.uncertain()
		}
		r, err := s.decode(raw)
		if err != nil || !s.follows(head, history, r) {
			return nil, 0, nil, s.uncertain()
		}
		if visit != nil {
			if err := visit(r); err != nil {
				return nil, 0, nil, err
			}
		}
		d := sha256.Sum256(raw)
		copy := handoff.CopyRecord(r)
		head = &repo.HandoffHead{Record: &copy, Digest: d, EmptyRetirementChain: (head.Record == nil || head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0}
		// Replay checks need only these immutable identity projections. Do not
		// retain every full retirement payload across the bounded chain scan.
		history = append(history, handoff.Record{Stage: r.Stage, Publication: r.Publication, Consumption: r.Consumption})
	}
	return nil, 0, nil, s.uncertain()
}

// Called only after record/transition validation. The independently scanned
// prefix, never a caller's head flag, decides cross-build compatibility.
func crossesBuild(r handoff.Record) bool {
	return r.Stage == handoff.Consumed && r.Consumption.NextBinding.BuildID != r.Publication.Binding.BuildID
}

// At cycle boundaries no old origin, host lifetime, child launch, successor
// attempt or generation may be reused, even after several successful cycles.
func reused(history []handoff.Record, r handoff.Record) bool {
	for _, old := range history {
		if r.Stage == handoff.Captured && old.Stage == handoff.Captured {
			a, b := old.Publication, r.Publication
			if a.HandoffID == b.HandoffID || a.Binding.BackendGeneration == b.Binding.BackendGeneration || a.Binding.HostLifetimeID == b.Binding.HostLifetimeID || a.Binding.ChildLaunchID == b.Binding.ChildLaunchID {
				return true
			}
		}
		if r.Stage == handoff.Consumed {
			if old.Stage == handoff.Captured && (old.Publication.Binding.HostLifetimeID == r.Consumption.NextBinding.HostLifetimeID || old.Publication.Binding.ChildLaunchID == r.Consumption.NextBinding.ChildLaunchID) {
				return true
			}
			if old.Stage == handoff.Captured && old.Publication.Binding.BackendGeneration == r.Consumption.Next.BackendGeneration {
				return true
			}
			if old.Stage == handoff.Consumed && (old.Consumption.Next.BackendGeneration == r.Consumption.Next.BackendGeneration || old.Consumption.AttemptID == r.Consumption.AttemptID) {
				return true
			}
		}
	}
	return false
}
func (r *Repository) Load(ctx context.Context) (*repo.HandoffHead, error) {
	if r == nil || r.owner == nil {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	h, _, _, err := s.scan(ctx)
	return h, err
}

// follows reports whether r may be the step after the validated prefix.
func (s *owner) follows(head *repo.HandoffHead, history []handoff.Record, r handoff.Record) bool {
	return s.bound(r) && s.roots.Rules.ValidateTransition(head.Record, head.Digest, r) == nil && (head.EmptyRetirementChain || !crossesBuild(r)) && !reused(history, r)
}

// after is the head of record r, encoded as raw, following head.
func after(head *repo.HandoffHead, r handoff.Record, raw []byte) *repo.HandoffHead {
	return &repo.HandoffHead{Record: &r, Digest: sha256.Sum256(raw), EmptyRetirementChain: (head.Record == nil || head.EmptyRetirementChain) && len(r.Receipt.Write.Turns) == 0}
}
func (r *Repository) Publish(ctx context.Context, expected [32]byte, next handoff.Record) (*repo.HandoffHead, error) {
	if r == nil || r.owner == nil {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	next = handoff.CopyRecord(next)
	raw, err := s.encode(next)
	if err != nil || !s.bound(next) {
		return nil, fail(Invalid, false)
	}
	h, index, history, err := s.scan(ctx)
	if err != nil {
		return nil, err
	}
	// A Terminated stage is complete only through Prepare and Finalize.
	if h.Digest != expected || !s.follows(h, history, next) || index > maxSteps || next.Stage == handoff.Terminated {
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
	return after(h, next, raw), nil
}

// Prepare writes a Terminated step's attempt and keeps it open; its commit is
// written only by Finalize. Until then the repository's own reads, like every
// other reader, refuse the step as UNKNOWN.
func (r *Repository) Prepare(ctx context.Context, expected [32]byte, next handoff.Record) (repo.HandoffPreparation, error) {
	if r == nil || r.owner == nil {
		return nil, fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	next = handoff.CopyRecord(next)
	raw, err := s.encode(next)
	if err != nil || !s.bound(next) || next.Stage != handoff.Terminated {
		return nil, fail(Invalid, false)
	}
	prefix, read := digested(s.disk.read)
	h, index, history, err := s.scanFrom(ctx, read, nil)
	if err != nil {
		return nil, err
	}
	if h.Digest != expected || !s.follows(h, history, next) || index > maxSteps {
		return nil, fail(Refused, false)
	}
	if ctx.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	held, err := s.disk.prepare(ctx, index, raw)
	if err != nil {
		return nil, s.uncertain()
	}
	s.provisional = &preparation{owner: s, index: index, expected: expected, record: next, raw: raw, prefix: prefix(), held: held}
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
func (p *preparation) Finalize(ctx context.Context) (*repo.HandoffHead, error) {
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

// Close releases only owned descriptors. It never removes a claim, attempt,
// committed record or unknown fence, and can never discharge uncertainty.
func (r *Repository) Close() error {
	if r == nil || r.owner == nil {
		return fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closeErr
	}
	s.closed = true
	var held error
	if s.provisional != nil {
		held = s.provisional.release()
	}
	if errors.Join(held, s.disk.close()) != nil {
		s.poisoned = true
		s.closeErr = fail(Unknown, true)
	}
	return s.closeErr
}

// Guard is dedicated policy serialization; it is distinct from the repository
// IO mutex and from the actual retiring lifecycle owner's gate.
func (r *Repository) Guard() domainowner.Gate {
	if r == nil || r.owner == nil {
		return nil
	}
	return &r.owner.policyGuard
}

func (r *Repository) Digest(value handoff.Record) ([32]byte, error) {
	if r == nil || r.owner == nil {
		return [32]byte{}, fail(Invalid, false)
	}
	raw, err := r.owner.encode(value)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

func boundedDepth(raw []byte) bool {
	depth := 0
	quoted, escape := false, false
	for _, c := range raw {
		if quoted {
			if escape {
				escape = false
			} else if c == '\\' {
				escape = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		if c == '"' {
			quoted = true
		} else if c == '{' || c == '[' {
			depth++
			if depth > 24 {
				return false
			}
		} else if c == '}' || c == ']' {
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return !quoted && depth == 0
}

func (r *Repository) Fence(ctx context.Context) error {
	if r == nil || r.owner == nil || ctx == nil {
		return fail(Invalid, false)
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return fail(Unknown, true)
	}
	if !s.poisoned {
		s.poisoned = true
		s.fenceErr = s.disk.poison()
	}
	return s.fenceErr
}
