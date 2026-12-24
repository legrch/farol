//go:build unix

// Package filesystem reads the local files that may be a Codex. It writes and
// runs nothing.
package filesystem

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

var _ client.Executables = Executables{}

// Executables is the local filesystem.
type Executables struct{}

// Entry does not follow the name. A name that cannot be read holds nothing.
func (Executables) Entry(name string) codex.Entry {
	info, err := os.Lstat(name)
	if err != nil {
		return codex.Absent
	}
	if info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return codex.Named
	}
	return codex.Other
}

// Resolve follows every link of the name and spells the file as the platform
// stores it, which is what the probe compares with.
func (Executables) Resolve(name string) (string, codex.Refusal) {
	var target unix.Stat_t
	if err := unix.Stat(name, &target); errors.Is(err, unix.ELOOP) {
		return "", codex.SymlinkLoop
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil || !filepath.IsAbs(resolved) {
		return "", codex.Unreadable
	}
	canonical, err := stored(resolved)
	if err != nil {
		return "", codex.Unreadable
	}
	return canonical, ""
}

// Versions lists one directory, one level.
func (Executables) Versions(directory string) []string {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// Identify reads the file through one descriptor. The descriptor and the name
// must say the same before and after.
func (Executables) Identify(ctx context.Context, path string) codex.Identified {
	// Not blocking: a name swapped for a pipe must not hold the read.
	descriptor, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return codex.Identified{Refusal: codex.Unreadable}
	}
	file := os.NewFile(uintptr(descriptor), path)
	defer file.Close()
	return read(ctx, file, path)
}
