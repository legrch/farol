// Package scratch owns the one empty private directory a selected Codex read is
// given as its scratch root. It allocates at most once below the trusted temp
// parent, holds every original descriptor, and never deletes what it created.
package scratch

import (
	"context"
	"sync"

	"github.com/legrch/farol/pkg/profile"
)

// Root is an observation, never authority. Path is disclosed by
// Open only after the original named child, pins, physical spelling and empty
// inventory have been qualified. NativeBoundary still verifies before Launch;
// this scratch does not select or replace ExpectedCodexHome (the server HOME).
type Root struct {
	Path           string
	Device, Inode  uint64
	OwnerUID, Mode uint32
}

// The trusted caller supplies these separately, after joining the ORIGINAL
// client exit and every ORIGINAL read handler. Neither is inferred from context
// cancellation, a close request, metadata, a PID, or this resource's observation.
type Joined struct {
	OriginalClientExit  bool
	ReadHandlersDrained bool
}

// Retention records the ORIGINAL observed identities, even when the namespace
// changes later. Created means mkdir reported success, not atomic provenance.
// With Qualified=false, Path is only the attempted artifact location and Child
// identity can be unknown (zero). Observation is the final check failure, if any.
// Released is true only if all original descriptor closes reported success.
// Every directory, including a successful empty scratch, is deliberately kept.
type Retention struct {
	Parent, Child                           Root
	Attempted, Created, Qualified, Released bool
	Observation                             Code
}

// Resource is one selected read's scratch lifetime, held for trusted
// NativeRuntime wiring. Construction is inert. trustedTemp must be the explicit
// trusted app.getPath("temp") value in canonical physical spelling, never
// request/body, HOME, cwd or a discovered fallback. Copies share one serialized
// lifetime.
type Resource struct{ owner *owner }

// New binds the native system. It performs no IO.
func New(trustedTemp string) *Resource {
	return NewWith(trustedTemp, nativeSystem())
}

// System is the native port. It is exported only so CPU tests, here and at the
// composition root, can be deterministic; production wiring uses New.
// Each directory open and the one mkdir have no retry/adoption path. Empty must
// perform a bounded inventory of the held child, without changing its contents.
type System interface {
	profile.OS
	Name() (string, error)
	Mkdir(int, string) error
	Empty(int) error
}

type owner struct {
	mu                 sync.Mutex
	os                 System
	parentPath         string
	uid                uint32
	dirs               []profile.Directory
	attempted, closing bool
	failure, closeErr  error
	retained           Retention
}

// NewWith is New over an explicit system.
func NewWith(parent string, native System) *Resource {
	return &Resource{owner: &owner{os: native, parentPath: parent}}
}

// Open makes at most one allocation/open attempt. Later calls only requalify the
// original pins and empty inventory; every failure is sticky, including cancelled
// observations. No path is returned on failure. No same-UID namespace exclusion
// or continued emptiness between observation and the consumer's use is claimed.
func (q *Resource) Open(ctx context.Context) (Root, error) {
	if q == nil || q.owner == nil {
		return Root{}, fail(Invalid)
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return Root{}, fail(Closed)
	}
	if s.failure != nil {
		return Root{}, s.failure
	}
	if !s.attempted {
		s.attempted = true
		s.retained.Attempted = true
		if err := s.allocate(ctx); err != nil {
			s.failure = classify(err)
		}
	}
	if s.failure == nil {
		s.failure = s.observe(ctx)
	}
	if s.failure != nil {
		return Root{}, s.failure
	}
	s.retained.Qualified = true
	return s.retained.Child, nil
}

// Retention reports the evidence held so far. It performs no IO and decides
// nothing: an open resource stays open. A missing owner has no evidence.
func (q *Resource) Retention() Retention {
	if q == nil || q.owner == nil {
		return Retention{}
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retained
}
