// Package mutation implements Computer's existing private mutation journal.
// It owns storage only: no authority, task lifecycle, executor or client ACK.
package mutation

import (
	"context"
	"errors"
	"sync"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

const maxRecordBytes = 64 * 1024

var errExists = errors.New("mutation target already exists")

// Failure never carries a path or raw OS diagnostic. An unknown publication
// fences this retained writer; a different constructor is not recovery authority.
type Failure struct {
	Code  string
	owner identity.Client
}

func (e *Failure) Error() string { return e.Code }

// ForeignTo recognizes a valid record of the other kind at this exact key.
func (e *Failure) ForeignTo(caller identity.Client) bool {
	return e != nil && e.owner.Valid() && e.owner != caller
}

func failure(code string) error {
	return &Failure{Code: code}
}

func settledRefusal() error {
	return failure("COMPUTER_MUTATION_STORE_NOT_SETTLED")
}

func unavailable() error {
	return failure("COMPUTER_MUTATION_STORE_UNAVAILABLE")
}

func unknown() error {
	return failure("WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
}

// storage is a private CPU-test seam. Production always selects its native
// adapter, retained descriptors and exclusive writer lock. Reads never repair.
type storage interface {
	check() error
	read(string) ([]byte, error)          // nil means a qualified ENOENT, never an IO error
	create(string, []byte) error          // durable create-only; errExists cannot authorize execution
	replace(string, []byte, []byte) error // exact previous bytes; durable terminal publication
	close() error
}

type Repo struct {
	mu       sync.Mutex
	disk     storage
	closed   bool
	fenced   bool
	closeErr error
	// unsettled is when each write that never settled was recorded, by the key of
	// its record. A set is never changed, only replaced.
	unsettled map[string]time.Time
}

var _ repoport.MutationJournal = (*Repo)(nil)

func newRepository(d storage) *Repo {
	return &Repo{disk: d}
}

func (r *Repo) ready(ctx context.Context) error {
	if r != nil && r.disk != nil && !r.closed && r.fenced {
		return unknown()
	}
	return r.readable(ctx)
}

// readable is ready without the writer's fence.
func (r *Repo) readable(ctx context.Context) error {
	if r == nil || r.disk == nil || r.closed {
		return unavailable()
	}
	if ctx == nil || ctx.Err() != nil {
		return failure("WORKSPACE_MUTATION_CANCELLED")
	}
	if r.disk.check() != nil {
		return unavailable()
	}
	return nil
}

// Close releases this owner's descriptors exactly once. It removes no file,
// clears no operation, and supplies no clean-retirement or successor permission.
func (r *Repo) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return r.closeErr
	}
	r.closed = true
	if r.disk == nil || r.disk.close() != nil {
		r.closeErr = unavailable()
		return r.closeErr
	}
	return nil
}
