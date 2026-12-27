//go:build unix

package stage

import (
	"context"
	"encoding/hex"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// Recheck reads the kept archive through a held descriptor and changes nothing.
func (s *Stage) Recheck(ctx context.Context, root, handle string, want download.Archive) error {
	unknown := download.Uncertain(download.ReasonCleanup)
	if ctx.Err() != nil {
		return unknown
	}
	a, before, err := s.admit(root, handle, want, unix.O_RDONLY)
	if err != nil {
		return err
	}
	result := a.recheck(ctx, before, want)
	if err := a.system.close(a.file); err != nil {
		result = unknown
	}
	if err := a.directory.Close(); err != nil {
		result = unknown
	}
	return result
}

func (a *archive) recheck(ctx context.Context, before unix.Stat_t, want download.Archive) error {
	unknown := download.Uncertain(download.ReasonCleanup)
	if ctx.Err() != nil || !a.is(before) {
		return unknown
	}
	if before.Size != want.Size {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	digest := newDigest()
	buffer := make([]byte, 64*1024)
	for at := int64(0); at < want.Size; {
		part := buffer[:min(int64(len(buffer)), want.Size-at)]
		count, err := interrupted(func() (int, error) {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			return a.system.read(int(a.file.Fd()), part, at)
		})
		if err != nil || count < 1 || count > len(part) {
			return unknown
		}
		_, _ = digest.Write(part[:count])
		at += int64(count)
	}
	if ctx.Err() != nil || !a.is(before) {
		return unknown
	}
	if hex.EncodeToString(digest.Sum(nil)) != want.SHA256 {
		return download.Refuse(selection.PackageMismatch, download.ReasonVerify)
	}
	return nil
}
