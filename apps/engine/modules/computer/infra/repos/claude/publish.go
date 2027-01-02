package claude

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/durable"
)

func (r *Repo) PublishLaunch(ctx context.Context, value claude.Launch) error {
	data, err := encode(value)
	if err != nil {
		return err
	}
	return r.change(ctx, true, func(dir *durable.Dir) (bool, error) {
		name, err := descriptor.Name(".launch-", 16, ".tmp")
		if err != nil {
			return false, domain.ErrLifecycleMarker
		}
		file, err := dir.Create(name)
		if err != nil {
			return false, domain.ErrLifecycleMarker
		}
		fd := int(file.Fd())
		err = durable.Write(file, data, func() error { return r.sync(fd) })
		if err != nil || ctx.Err() != nil || !r.private(dir) {
			dir.Remove(name)
			return false, domain.ErrLifecycleMarker
		}
		if err := dir.Rename(name, pointer); err != nil {
			dir.Remove(name)
			return errors.Is(err, unix.EIO), domain.ErrLifecycleMarker
		}
		return true, nil
	})
}
