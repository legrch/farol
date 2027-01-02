//go:build unix

package filesystem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const chunk = 64 << 10

func read(ctx context.Context, file *os.File, path string) codex.Identified {
	var opened, after, named unix.Stat_t
	descriptor := int(file.Fd())
	if unix.Fstat(descriptor, &opened) != nil {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	facts := codex.Facts{
		Regular:     opened.Mode&unix.S_IFMT == unix.S_IFREG,
		Owner:       opened.Uid,
		Effective:   uint32(os.Geteuid()),
		Permissions: uint32(opened.Mode & 0o777),
		Size:        opened.Size,
	}
	identity := identityOf(&opened)
	if refusal := codex.Admit(facts); refusal != "" {
		return codex.Identified{
			Identity: identity,
			Refusal:  refusal,
			Measured: refusal == codex.Writable || refusal == codex.Oversize,
		}
	}
	// Only the inspected size: a growing file must not extend the read.
	digest := sha256.New()
	buffer := make([]byte, chunk)
	for left := opened.Size; left > 0; {
		if ctx.Err() != nil {
			return codex.Identified{Refusal: codex.Unreadable}
		}
		count, err := file.Read(buffer[:min(left, chunk)])
		digest.Write(buffer[:count])
		left -= int64(count)
		if err == io.EOF && left > 0 {
			return codex.Identified{Refusal: codex.Changed}
		}
		if err != nil && err != io.EOF {
			return codex.Identified{Refusal: codex.Unreadable}
		}
	}
	if unix.Fstat(descriptor, &after) != nil || unix.Lstat(path, &named) != nil ||
		!unchanged(&opened, &after) || !unchanged(&opened, &named) {
		return codex.Identified{Refusal: codex.Changed}
	}
	identity.Digest = hex.EncodeToString(digest.Sum(nil))
	return codex.Identified{Identity: identity}
}

func identityOf(info *unix.Stat_t) codex.Identity {
	return codex.Identity{
		Device:   uint64(info.Dev),
		Inode:    uint64(info.Ino),
		Size:     info.Size,
		Modified: info.Mtim.Nano(),
		Status:   info.Ctim.Nano(),
	}
}

func unchanged(a, b *unix.Stat_t) bool {
	return identityOf(a) == identityOf(b) && a.Mode == b.Mode && a.Uid == b.Uid && a.Gid == b.Gid
}
