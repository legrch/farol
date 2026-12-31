//go:build darwin || linux

package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/limit"
	"golang.org/x/sys/unix"
)

// scanBatch bounds the memory of a directory scan, not its length.
const scanBatch = 256

func (d *disk) readFile(name string, maximum int) ([]byte, bool, error) {
	fd, err := unix.Openat(d.dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fail(Refused, false)
	}
	f := os.NewFile(uintptr(fd), name)
	before, err := descriptor.Stat(fd)
	if err != nil || !descriptor.Private(before, unix.S_IFREG, 0600, d.roots.Chat.Identity.OwnerUID) || before.Size < 1 || before.Size > int64(maximum) {
		f.Close()
		return nil, false, fail(Unknown, true)
	}
	raw, err := limit.Read(f, int64(maximum))
	after, se := descriptor.Stat(fd)
	var named unix.Stat_t
	ok := err == nil && se == nil && descriptor.Stable(before, after) && unix.Fstatat(d.dir, name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && descriptor.Stable(named, after)
	closed := f.Close()
	if !ok || closed != nil {
		return nil, false, fail(Unknown, true)
	}
	return raw, true, nil
}
func (d *disk) read(ctx context.Context, index int) ([]byte, bool, error) {
	if ctx.Err() != nil || d.check() != nil {
		return nil, false, fail(Unknown, true)
	}
	raw, attempt, err := d.readFile(stepName(index, "attempt"), maxBytes)
	if err != nil {
		return nil, false, err
	}
	committed, commit, err := d.readFile(stepName(index, "commit"), 64)
	if err != nil {
		return nil, false, err
	}
	if !attempt && !commit {
		if d.inventory(ctx, index) != nil {
			return nil, false, fail(Unknown, true)
		}
		return nil, false, nil
	}
	if !attempt || !commit {
		return nil, false, fail(Unknown, true)
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(committed, []byte(hex.EncodeToString(sum[:]))) {
		return nil, false, fail(Unknown, true)
	}
	if d.check() != nil || ctx.Err() != nil {
		return nil, false, fail(Unknown, true)
	}
	return raw, true, nil
}

// unresolved reports positive evidence of an unresolved publication in the
// held Chat directory: the unknown fence, or a step with only one of its files.
// It means nothing while another owner holds the claim and may be writing.
func (d *disk) unresolved() bool {
	if d.fenced() {
		return true
	}
	for index := 1; index <= maxSteps; index++ {
		if d.named(stepName(index, "attempt")) != d.named(stepName(index, "commit")) {
			return true
		}
	}
	return false
}

// fenced reports the durable unknown fence, which no owner ever removes.
func (d *disk) fenced() bool {
	return d.named(unknownName)
}

func (d *disk) named(name string) bool {
	var meta unix.Stat_t
	return unix.Fstatat(d.dir, name, &meta, unix.AT_SYMLINK_NOFOLLOW) == nil
}

// each visits every name of the open directory, in batches and to its end. The
// total has no limit: Chat keeps unrelated files, and a limit that counts them
// fences a healthy store. A finished context stops it between batches.
func (d *disk) each(ctx context.Context, f *os.File, visit func(string) error) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := d.batch(f, scanBatch)
		for _, name := range names {
			if err := visit(name); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// inventory refuses gaps, orphan commits, unexpected handoff artifacts, or a
// removed claim followed by retained evidence. Unrelated Chat files are not
// decoded, modified, counted or treated as retirement evidence.
func (d *disk) inventory(ctx context.Context, firstMissing int) error {
	fd, err := unix.Openat(d.dir, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail(Unknown, true)
	}
	f := os.NewFile(uintptr(fd), "chat-handoff-directory")
	err = d.each(ctx, f, func(name string) error {
		if !strings.HasPrefix(name, "chat-handoff") || name == claimName {
			return nil
		}
		if name == unknownName {
			return fail(Unknown, true)
		}
		suffix := strings.TrimPrefix(name, "chat-handoff-")
		parts := strings.Split(suffix, ".")
		if len(parts) != 2 || (parts[1] != "attempt" && parts[1] != "commit") {
			return fail(Unknown, true)
		}
		index, err := strconv.Atoi(parts[0])
		if err != nil || index < 1 || index > maxSteps || name != stepName(index, parts[1]) || index >= firstMissing {
			return fail(Unknown, true)
		}
		return nil
	})
	closed := f.Close()
	if err != nil || closed != nil {
		return fail(Unknown, true)
	}
	return nil
}
