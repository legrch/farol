//go:build darwin || linux

// Package evidence writes a support report into the file the owner chose. The
// folder is theirs, not Farol's, so it is opened once and every later step is
// relative to that descriptor: the file is staged beside its target as a
// private file and renamed over it. Only an absent target or one plain file of
// this user with one name is replaced. No path is part of an error.
package evidence

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/pkg/descriptor"
)

const (
	codeUnsafe = "SUPPORT_EXPORT_UNSAFE"
	codeFailed = "SUPPORT_EXPORT_FAILED"
	// codeUnknown says that the report may be there.
	codeUnknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN"
)

// Repo writes the chosen file. The zero value is ready.
type Repo struct {
	// step runs before the named step of a replacement and fails it with its
	// error; nil outside tests.
	step func(name string) error
	// system names the platform whose sync is taken; empty is this one.
	system string
}

var _ repoport.Evidence = Repo{}

func unsafe() error {
	return failure.New(failure.Refused, codeUnsafe)
}

// unchanged is a failure before the rename: the target is as it was.
func unchanged() error {
	return failure.New(failure.Refused, codeFailed)
}

// uncertain is a failure from the rename on.
func uncertain() error {
	return failure.New(failure.Unknown, codeUnknown)
}

func (f Repo) at(name string) error {
	if f.step == nil {
		return nil
	}
	return f.step(name)
}

// ReplaceFile puts content at target with mode 0600 and answers its name.
func (f Repo) ReplaceFile(ctx context.Context, p repoport.ReplaceFileParams) (string, error) {
	publish := p.Publish

	// The folder is taken as written, not cleaned: ".." after a link means the
	// link's parent.
	folder, name := filepath.Split(p.Target)
	if !filepath.IsAbs(p.Target) || strings.ContainsRune(p.Target, 0) || name == "" || name == "." || name == ".." {
		return "", unsafe()
	}
	resolved, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return "", unchanged()
	}
	if f.at("open") != nil {
		return "", unchanged()
	}
	fd, err := unix.Open(resolved, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", unchanged()
	}
	parent := os.NewFile(uintptr(fd), "folder")
	defer parent.Close()
	held, err := descriptor.Stat(fd)
	if err != nil || held.Mode&unix.S_IFMT != unix.S_IFDIR || int(held.Uid) != os.Geteuid() {
		return "", unsafe()
	}
	if err := replaceable(fd, name); err != nil {
		return "", err
	}
	staged, err := f.stage(ctx, fd, p.Content)
	if err != nil {
		return "", err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = unix.Unlinkat(fd, staged, 0)
		}
	}()
	// The last checks, as near the rename as they can be: the path still names
	// the folder held, the target is still replaceable and the caller waits.
	if f.at("publish") != nil || ctx.Err() != nil {
		return "", unchanged()
	}
	var named unix.Stat_t
	if unix.Lstat(resolved, &named) != nil || !descriptor.Same(named, held) {
		return "", unsafe()
	}
	if err := replaceable(fd, name); err != nil {
		return "", err
	}
	// The caller decides once whether the report may still appear.
	if !publish() {
		return "", unchanged()
	}
	if err := errors.Join(f.at("rename"), unix.Renameat(fd, staged, fd, name)); err != nil {
		return "", uncertain()
	}
	renamed = true
	if f.at("settle") != nil || f.sync(parent) != nil {
		return "", uncertain()
	}
	return name, nil
}

// replaceable admits an absent target or one plain file of this user with one
// name. A link is refused, never followed.
func replaceable(folder int, name string) error {
	var found unix.Stat_t
	switch err := unix.Fstatat(folder, name, &found, unix.AT_SYMLINK_NOFOLLOW); {
	case errors.Is(err, unix.ENOENT):
		return nil
	case err != nil:
		return unchanged()
	case found.Mode&unix.S_IFMT != unix.S_IFREG || found.Nlink != 1 || int(found.Uid) != os.Geteuid():
		return unsafe()
	}
	return nil
}

// sync makes file durable. On macOS File.Sync asks the drive to flush, which a
// file system may refuse; an ordinary fsync is then the durability there is, as
// Node took it, and only its failure counts. Elsewhere File.Sync is that fsync,
// and a failed one is not asked again.
func (f Repo) sync(file *os.File) error {
	err := errors.Join(f.at("sync"), file.Sync())
	if err == nil || cmp.Or(f.system, runtime.GOOS) != "darwin" {
		return err
	}
	return errors.Join(f.at("fsync"), unix.Fsync(int(file.Fd())))
}

// stage writes the synced private sibling the rename publishes, and leaves
// nothing where it fails or where ctx has ended: a call into a folder that
// does not answer may return long after its caller left.
func (f Repo) stage(ctx context.Context, folder int, content []byte) (string, error) {
	staged, err := descriptor.Name(".farol-support-", 16, ".tmp")
	if err != nil || f.at("create") != nil {
		return "", unchanged()
	}
	fd, err := unix.Openat(folder, staged, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", unchanged()
	}
	file := os.NewFile(uintptr(fd), "report")
	// The mode is set on the descriptor: the umask may have taken bits away.
	err = errors.Join(f.at("mode"), file.Chmod(0o600))
	if err == nil {
		err = errors.Join(f.at("write"), ctx.Err())
	}
	if err == nil {
		_, err = file.Write(content)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = f.sync(file)
	}
	if closed := errors.Join(f.at("close"), file.Close()); err == nil {
		err = closed
	}
	if err != nil {
		_ = unix.Unlinkat(folder, staged, 0)
		return "", unchanged()
	}
	return staged, nil
}
