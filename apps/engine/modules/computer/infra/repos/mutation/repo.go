// Package mutation implements Computer's existing private mutation journal.
// It owns storage only: no authority, task lifecycle, executor or client ACK.
package mutation

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/disk"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
	"github.com/legrch/farol/pkg/profile"
)

// Root and SettledSelection are what the trusted composition hands to this
// journal.
type Root = disk.Root
type SettledSelection = disk.SettledSelection

// storage is a private CPU-test seam. Production always selects its native
// adapter, retained descriptors and exclusive writer lock. Reads never repair.
type storage interface {
	Check() error
	Read(string) ([]byte, error)          // nil means a qualified ENOENT, never an IO error
	Create(string, []byte) error          // durable create-only; ErrExists cannot authorize execution
	Replace(string, []byte, []byte) error // exact previous bytes; durable terminal publication
	Close() error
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
		return fault.Unknown()
	}
	return r.readable(ctx)
}

// readable is ready without the writer's fence.
func (r *Repo) readable(ctx context.Context) error {
	if r == nil || r.disk == nil || r.closed {
		return fault.Unavailable()
	}
	if ctx == nil || ctx.Err() != nil {
		return fault.NewFailure("WORKSPACE_MUTATION_CANCELLED")
	}
	if r.disk.Check() != nil {
		return fault.Unavailable()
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
	if r.disk == nil || r.disk.Close() != nil {
		r.closeErr = fault.Unavailable()
		return r.closeErr
	}
	return nil
}

// RootOf maps the computer profile root the start verified to the mutation root.
func RootOf(computer profile.Root) Root {
	return Root{
		Path:     computer.Path,
		Device:   computer.Device,
		Inode:    computer.Inode,
		OwnerUID: computer.OwnerUID,
	}
}

func validRoot(r Root) bool {
	return filepath.IsAbs(r.Path) && r.Path != "/" && len(r.Path) <= 4096 && filepath.Clean(r.Path) == r.Path && !strings.ContainsAny(r.Path, "\x00\r\n") && r.Device != 0 && r.Inode != 0
}

func New(ctx context.Context, root Root) (*Repo, error) {
	if ctx == nil || ctx.Err() != nil || !validRoot(root) {
		return nil, fault.Unavailable()
	}
	native, err := disk.OpenNative(ctx, root)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		_ = native.Close()
		return nil, fault.Unavailable()
	}
	return newRepository(native), nil
}
