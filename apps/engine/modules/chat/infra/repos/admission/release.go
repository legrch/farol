//go:build darwin || linux

package admission

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"golang.org/x/sys/unix"
)

// Release removes the record of a turn. An absent record is released too, once
// the directory is synced, so that an earlier removal whose sync failed is not
// taken for a durable one without it.
func (r *Repository) Release(ctx context.Context, keySHA256 string) repo.TurnRelease {
	if !digest.Valid(keySHA256) || ctx.Err() != nil {
		return repo.ReleaseUnavailable
	}
	records, err := r.hold(ctx)
	if errors.Is(err, errMissing) {
		return repo.TurnReleased
	}
	if err != nil {
		return repo.ReleaseUnavailable
	}
	defer records.file.Close()
	if !records.current() {
		return repo.ReleaseUnavailable
	}
	name := keySHA256 + suffix
	err = r.system.unlinkat(records.descriptor(), name, 0)
	if err != nil && !errors.Is(err, unix.ENOENT) {
		if r.lookup(records, name) == existent {
			return repo.ReleaseUnavailable
		}
		return repo.ReleaseUnknown
	}
	if r.system.sync(records.file) != nil || !records.current() {
		return repo.ReleaseUnknown
	}
	return repo.TurnReleased
}
