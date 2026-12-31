// Package handoff persists Chat-owned retirement evidence, never journal recovery.
package handoff

import (
	"context"
	"errors"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
}

// RootsOf maps a qualified profile and its Chat directory: the profile root is
// the parent, and both directories have the owner that was qualified for Chat.
func RootsOf(binding profile.Binding, chat profile.Root) Roots {
	return Roots{
		ProfileID: binding.ProfileID,
		Parent:    Root{Path: binding.Root, Identity: journal.Root{Device: binding.Device, Inode: binding.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      Root{Path: chat.Path, Identity: journal.Root{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}

type Code string

func (c Code) Error() string {
	return string(c)
}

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

func (f *Failure) Error() string {
	return string(f.Code)
}

func (f *Failure) Unwrap() error { return f.Code }

func fail(c Code, unknown bool) error {
	return &Failure{Code: c, OutcomeUnknown: unknown}
}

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
type Repository struct{ owner *holder }
type holder struct {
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

var _ repo.HandoffStore = (*Repository)(nil)

var _ repo.HandoffHistoryStore = (*Repository)(nil)

func New(ctx context.Context, roots Roots) (*Repository, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, fail(Cancelled, false)
	}
	d, err := openDisk(ctx, roots)
	if err != nil {
		return nil, err
	}
	return &Repository{owner: &holder{roots: roots, disk: d}}, nil
}

func (s *holder) check(ctx context.Context) error {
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
func (s *holder) uncertain() error {
	if !s.poisoned {
		s.poisoned = true
		s.fenceErr = s.disk.poison()
	}
	return fail(Unknown, true)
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
