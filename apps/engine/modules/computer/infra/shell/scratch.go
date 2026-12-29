package shell

import (
	"context"
	"errors"
	"os"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"golang.org/x/sys/unix"
)

// The process producer checks this identity again before launch.
func newScratch(ctx context.Context) (Scratch, error) { return scratchIn(ctx, "/private/tmp") }

func scratchIn(ctx context.Context, parent string) (Scratch, error) {
	if ctx == nil || ctx.Err() != nil {
		return Scratch{}, ErrUnavailable
	}
	path, err := os.MkdirTemp(parent, "farol-shell-")
	if err != nil {
		return Scratch{}, ErrUnavailable
	}
	var metadata unix.Stat_t
	if unix.Lstat(path, &metadata) != nil || metadata.Mode&unix.S_IFMT != unix.S_IFDIR ||
		metadata.Uid != uint32(os.Geteuid()) || metadata.Ino == 0 {
		return Scratch{}, ErrUnavailable
	}
	scratch := Scratch{Path: path, Identity: authority.RootIdentity{
		Device: strconv.FormatUint(uint64(metadata.Dev), 10), Inode: strconv.FormatUint(uint64(metadata.Ino), 10)}}
	if metadata.Mode&07777 != 0700 || ctx.Err() != nil {
		scratch.discard()
		return Scratch{}, ErrUnavailable
	}
	return scratch, nil
}

// Descendants may still use the contents. Only rmdir decides emptiness.
func (s Scratch) discard() {
	var current unix.Stat_t
	if unix.Lstat(s.Path, &current) == nil && current.Mode&unix.S_IFMT == unix.S_IFDIR &&
		strconv.FormatUint(uint64(current.Dev), 10) == s.Identity.Device &&
		strconv.FormatUint(uint64(current.Ino), 10) == s.Identity.Inode {
		_ = unix.Rmdir(s.Path)
	}
}

type preparedShell struct {
	client.Selected
	scratch   Scratch
	attempted bool
}

func (l *preparedShell) DiscardUnused() {
	if !l.attempted {
		l.scratch.discard()
	}
}

func (l *preparedShell) Spawn(ctx context.Context, request client.Spawn) (client.Child, error) {
	l.attempted = true
	child, err := l.Selected.Spawn(ctx, request)
	var refusal *process.NativeFailure
	if child == nil && errors.As(err, &refusal) && refusal != nil && !refusal.Unknown {
		l.scratch.discard()
	}
	if err == nil && child != nil {
		go l.scratch.after(child)
	}
	return child, err
}

// Observe the native waiter's final facts independently of the caller's
// deadline and collection. Read copies buffered output without reopening TMPDIR.
func (s Scratch) after(child client.Child) {
	done, ok := child.(interface{ WaitForCompletion(context.Context) error })
	ctx := context.Background()
	if !ok || done.WaitForCompletion(ctx) != nil {
		return
	}
	result, err := child.Read(ctx, client.Window{})
	if err == nil && result != nil && result.Coherent() && result.Completed() != process.Unknown {
		s.discard()
	}
}
