//go:build unix

package tunnel

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// Where the connector keeps its profiles, state and runtime files under one
// private root, and the checked reads and writes of those files. A planted
// link or a foreign file is refused instead of followed. The pid file is the
// client's own note: nothing here reads it.

const maximumHealthURLBytes = 256

var errUnsafe = failure.New(failure.Refused, "CONNECTOR_RUNTIME_UNSAFE")

var loopbackURL = regexp.MustCompile(`^(?i:http)://127\.0\.0\.1:([0-9]+)/?$`)

func profileRoot(root string) string   { return filepath.Join(root, "profiles") }
func stateRoot(root string) string     { return filepath.Join(root, "state") }
func runtimeRoot(root string) string   { return filepath.Join(root, "runtime") }
func healthURLFile(root string) string { return filepath.Join(runtimeRoot(root), "health.url") }
func pidFile(root string) string       { return filepath.Join(runtimeRoot(root), "tunnel-client.pid") }

// owned reports the link count of a file of this user.
func owned(info fs.FileInfo) (links uint64, ok bool) {
	status, ok := info.Sys().(*syscall.Stat_t)
	if !ok || status.Uid != uint32(os.Geteuid()) {
		return 0, false
	}
	return uint64(status.Nlink), true
}

func ensureRoots(root string) error {
	for _, directory := range []string{root, profileRoot(root), stateRoot(root), runtimeRoot(root)} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return errUnsafe
		}
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() {
			return errUnsafe
		}
		if _, ok := owned(info); !ok {
			return errUnsafe
		}
		if info.Mode().Perm()&0o077 != 0 && os.Chmod(directory, 0o700) != nil {
			return errUnsafe
		}
	}
	return nil
}

func removeRuntimeFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return errUnsafe
	}
	if links, ok := owned(info); !ok || links != 1 {
		return errUnsafe
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errUnsafe
	}
	return nil
}

// readHealthURL returns the loopback base URL the client published, "" while
// there is none, and a failure for a file that cannot be trusted.
func readHealthURL(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maximumHealthURLBytes {
		return "", errUnsafe
	}
	if links, ok := owned(info); !ok || links != 1 {
		return "", errUnsafe
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errUnsafe
	}
	defer file.Close()
	value, err := io.ReadAll(io.LimitReader(file, maximumHealthURLBytes+1))
	if err != nil || len(value) > maximumHealthURLBytes {
		return "", errUnsafe
	}
	base := loopbackBase(string(value))
	if base != "" && info.Mode().Perm()&0o077 != 0 && file.Chmod(0o600) != nil {
		return "", errUnsafe
	}
	return base, nil
}

// loopbackBase admits only a plain http URL of 127.0.0.1 with an explicit,
// non-default port, and returns it in one spelling.
func loopbackBase(value string) string {
	value = strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || r == '\uFEFF' })
	found := loopbackURL.FindStringSubmatch(value)
	if found == nil {
		return ""
	}
	port, err := strconv.ParseUint(found[1], 10, 16)
	if err != nil || port == 0 || port == 80 {
		return ""
	}
	return "http://127.0.0.1:" + strconv.FormatUint(port, 10)
}
