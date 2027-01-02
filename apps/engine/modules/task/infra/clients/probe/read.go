//go:build darwin || linux

package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

const maximumSchema = 4 << 20

// stamp is a file as it was read: a write, a rename or a change of its rights
// moves one of these.
type stamp struct {
	device   uint64
	inode    uint64
	links    uint64
	size     int64
	mode     uint32
	owner    uint32
	modified unix.Timespec
	changed  unix.Timespec
}

func stampOf(s unix.Stat_t) stamp {
	return stamp{uint64(s.Dev), uint64(s.Ino), uint64(s.Nlink), s.Size, uint32(s.Mode), s.Uid, s.Mtim, s.Ctim}
}

// pinned is the executable a name leads to and the digest of its bytes.
type pinned struct {
	path   string
	sha256 string
	stamp  stamp
}

// stands reports that the canonical name still leads to the file that was read,
// by its stamp alone.
func (p pinned) stands() bool {
	var named unix.Stat_t
	return unix.Lstat(p.path, &named) == nil && stampOf(named) == p.stamp
}

// pin reads the executable in full. Another account may write neither the name
// nor the file it leads to.
func pin(ctx context.Context, name string) (pinned, error) {
	if !filepath.IsAbs(name) || strings.ContainsRune(name, 0) {
		return pinned{}, refuse(codex.SelectionInvalid)
	}
	unsafe := refuse(codex.ExecutableUnsafe)
	effective := uint32(os.Geteuid())
	var named, opened, after unix.Stat_t
	if unix.Lstat(name, &named) != nil || named.Uid != effective && named.Uid != 0 {
		return pinned{}, unsafe
	}
	if kind := named.Mode & unix.S_IFMT; kind != unix.S_IFREG && kind != unix.S_IFLNK {
		return pinned{}, unsafe
	}
	canonical, err := filepath.EvalSymlinks(name)
	if err != nil {
		return pinned{}, unsafe
	}
	// NONBLOCK: a pipe under that name must not hold the check.
	descriptor, err := unix.Open(canonical, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return pinned{}, unsafe
	}
	opened, digest, err := measure(ctx, os.NewFile(uintptr(descriptor), "codex"))
	if err != nil {
		return pinned{}, unsafe
	}
	// The bytes are those of the file that the name still leads to.
	if unix.Lstat(canonical, &after) != nil || stampOf(after) != stampOf(opened) {
		return pinned{}, unsafe
	}
	return pinned{
		path:   canonical,
		sha256: digest,
		stamp:  stampOf(opened),
	}, nil
}

var errUnmeasured = errors.New("executable was not measured")

func measure(ctx context.Context, f *os.File) (opened unix.Stat_t, digest string, err error) {
	defer f.Close()
	if unix.Fstat(int(f.Fd()), &opened) != nil {
		return opened, "", errUnmeasured
	}
	if codex.Admit(codex.Facts{
		Regular:     opened.Mode&unix.S_IFMT == unix.S_IFREG,
		Owner:       opened.Uid,
		Effective:   uint32(os.Geteuid()),
		Permissions: uint32(opened.Mode) & 0o777,
		Size:        opened.Size,
	}) != "" || opened.Mode&0o111 == 0 {
		return opened, "", errUnmeasured
	}
	sum, buffer, read := sha256.New(), make([]byte, 1<<20), int64(0)
	for {
		if ctx.Err() != nil {
			return opened, "", ctx.Err()
		}
		n, err := f.Read(buffer)
		_, _ = sum.Write(buffer[:n])
		if read += int64(n); read > opened.Size {
			return opened, "", errUnmeasured
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return opened, "", err
		}
	}
	if read != opened.Size {
		return opened, "", errUnmeasured
	}
	return opened, hex.EncodeToString(sum.Sum(nil)), nil
}

// owned reports a directory of this account that is no link.
func owned(directory string) bool {
	var info unix.Stat_t
	return unix.Lstat(directory, &info) == nil && info.Mode&unix.S_IFMT == unix.S_IFDIR && info.Uid == uint32(os.Geteuid())
}

// within reads the files of one generated schema. The leaf is opened without
// following it, and no directory above it inside the schema may be a link.
func within(root string) source {
	return func(name string) (file, error) {
		target := filepath.Join(root, filepath.FromSlash(name))
		if !filepath.IsAbs(root) || !owned(root) || !owned(filepath.Dir(target)) {
			return file{}, refuse(codex.SchemaUnsafe)
		}
		descriptor, err := unix.Open(target, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return file{}, refuse(codex.SchemaUnsafe)
		}
		f := os.NewFile(uintptr(descriptor), "schema")
		defer f.Close()
		var info unix.Stat_t
		if unix.Fstat(descriptor, &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 ||
			info.Size < 2 || info.Size > maximumSchema || info.Uid != uint32(os.Geteuid()) {
			return file{}, refuse(codex.SchemaUnsafe)
		}
		raw, err := io.ReadAll(io.LimitReader(f, maximumSchema+1))
		if err != nil || len(raw) > maximumSchema {
			return file{}, refuse(codex.SchemaUnsafe)
		}
		var value any
		if json.Unmarshal(raw, &value) != nil || record(value) == nil {
			return file{}, refuse(codex.SchemaInvalid)
		}
		return file{
			bytes: raw,
			value: record(value),
		}, nil
	}
}
