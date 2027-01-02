package claude

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
	"github.com/legrch/farol/pkg/limit"
)

func (r *Repo) ReadLaunch(ctx context.Context) (*claude.Launch, error) {
	if ctx.Err() != nil {
		return nil, domain.ErrLifecycleMarker
	}
	dir, err := r.open(false)
	if err != nil || dir == nil {
		return nil, err
	}
	value, err := read(dir)
	safe := r.private(dir)
	if dir.Close() != nil || !safe {
		return nil, domain.ErrLifecycleUnsafe
	}
	return value, err
}

func read(dir *durable.Dir) (*claude.Launch, error) {
	before, err := dir.Stat(pointer)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0o600, uint32(os.Geteuid())) || before.Size <= 0 || before.Size > maximum {
		return nil, domain.ErrLifecycleMarker
	}
	file, err := dir.Open(pointer, unix.O_RDONLY, 0)
	if err != nil {
		return nil, domain.ErrLifecycleMarker
	}
	held, ok := privateFile(dir, pointer, file)
	if !ok || !descriptor.Stable(before, held) {
		file.Close()
		return nil, domain.ErrLifecycleMarker
	}
	value, err := readHeld(dir, file, held)
	if file.Close() != nil {
		return nil, domain.ErrLifecycleMarker
	}
	return value, err
}

func readHeld(dir *durable.Dir, file *os.File, held unix.Stat_t) (*claude.Launch, error) {
	data, err := limit.Read(file, maximum)
	after, ok := privateFile(dir, pointer, file)
	if err != nil || int64(len(data)) != held.Size || !ok || !descriptor.Stable(held, after) {
		return nil, domain.ErrLifecycleMarker
	}
	return decode(data)
}
