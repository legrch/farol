package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"hash"
	"io"
	"math"
	"os"
	"regexp"
	"slices"

	"golang.org/x/sys/unix"
)

var legacyPreference = regexp.MustCompile(`^project-preference-(?:[a-f0-9-]{36}\.json|selections-[a-f0-9]{64})$`)

type legacyObservation struct {
	sum    [sha256.Size]byte
	count  int
	newest int64
}

// A profile can hold 4096 directories of 80 entries. Compare the two
// ordered metadata streams without keeping every path and stat in memory.
type legacyScan struct {
	legacyObservation
	stream hash.Hash
}

func fingerprintName(stream hash.Hash, name string, fp fingerprint) {
	_ = binary.Write(stream, binary.BigEndian, uint32(len(name)))
	_, _ = stream.Write([]byte(name))
	_ = binary.Write(stream, binary.BigEndian, fp)
}

// LegacyTasks observes metadata only. The caller retains exclusive custody of
// state and must revalidate this observation at its own effect boundary.
func LegacyTasks(ctx context.Context, state *os.File) (count int, newestNanos int64, err error) {
	if e := canceled(ctx); e != nil {
		return 0, 0, e
	}
	if state == nil {
		return 0, 0, ErrDependency
	}
	raw, e := native(ctx).conn(state)
	if e != nil {
		return 0, 0, nativeFailure(ctx, ErrDescriptor, e)
	}
	var result error
	e = raw.Control(func(fd uintptr) {
		var first, second legacyObservation
		first, result = observeLegacy(ctx, int(fd))
		if result != nil {
			return
		}
		second, result = observeLegacy(ctx, int(fd))
		if result != nil {
			return
		}
		if first != second {
			result = ErrStateChanged
			return
		}
		count, newestNanos = first.count, first.newest
		if count == 0 {
			newestNanos = 0
		}
	})
	if e != nil {
		return 0, 0, nativeFailure(ctx, ErrDescriptor, e, result)
	}
	if result != nil {
		return 0, 0, result
	}
	if e = canceled(ctx); e != nil {
		return 0, 0, e
	}
	return count, newestNanos, nil
}

func observeLegacy(ctx context.Context, state int) (legacyObservation, error) {
	root, err := held(ctx, state, ErrStateChanged)
	if err != nil {
		return legacyObservation{}, err
	}
	if !root.directory() || root.uid != uint32(unix.Geteuid()) || root.mode&0077 != 0 {
		return legacyObservation{}, ErrStateChanged
	}
	scan := legacyScan{stream: sha256.New()}
	scan.newest = math.MinInt64
	fingerprintName(scan.stream, "", root)
	if err = scan.walk(ctx, state, []string{"secure-mcp-connector", "computer-authority", "codex-task-journal"}); err != nil {
		return legacyObservation{}, err
	}
	last, err := held(ctx, state, ErrStateChanged)
	if err != nil {
		return legacyObservation{}, err
	}
	if last != root {
		return legacyObservation{}, ErrStateChanged
	}
	copy(scan.sum[:], scan.stream.Sum(nil))
	return scan.legacyObservation, canceled(ctx)
}

// Check the borrowed chain on the way back out, including the case where
// the last component did not exist.
func (s *legacyScan) walk(ctx context.Context, parent int, parts []string) error {
	if len(parts) == 0 {
		return s.entries(ctx, parent, true)
	}
	part := parts[0]
	fp, exists, err := named(ctx, parent, part, ErrStateChanged)
	if err != nil {
		return err
	}
	fingerprintName(s.stream, part, fp)
	if !exists {
		_, now, err := named(ctx, parent, part, ErrStateChanged)
		if err != nil {
			return err
		}
		if now {
			return ErrStateChanged
		}
		return nil
	}
	if !fp.directory() || fp.uid != uint32(unix.Geteuid()) || fp.mode&0022 != 0 || len(parts) == 1 && fp.mode&0077 != 0 {
		return ErrStateChanged
	}
	return legacyDir(ctx, parent, part, fp, func(fd int) error { return s.walk(ctx, fd, parts[1:]) })
}

func legacyDir(ctx context.Context, parent int, name string, pin fingerprint, read func(int) error) (err error) {
	fd, err := native(ctx).openat(parent, name, dirFlags, 0)
	if err != nil {
		return nativeFailure(ctx, ErrStateChanged, err)
	}
	defer closeOwned(ctx, &fd, &err)
	check := func() error {
		fp, err := held(ctx, fd, ErrStateChanged)
		if err != nil {
			return err
		}
		if fp != pin {
			return ErrStateChanged
		}
		return nil
	}
	if err = check(); err != nil {
		return err
	}
	if err = read(fd); err != nil {
		return err
	}
	if err = check(); err != nil {
		return err
	}
	fp, exists, err := named(ctx, parent, name, ErrStateChanged)
	if err != nil {
		return err
	}
	if !exists || fp != pin {
		return ErrStateChanged
	}
	return nil
}

func (s *legacyScan) entries(ctx context.Context, dir int, tasks bool) error {
	limit := 80
	if tasks {
		limit = 4096
	}
	names, err := legacyNames(ctx, dir, limit)
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, name := range names {
		fp, exists, err := named(ctx, dir, name, ErrStateChanged)
		if err != nil {
			return err
		}
		if !exists {
			return ErrStateChanged
		}
		fingerprintName(s.stream, name, fp)
		if tasks {
			if legacyPreference.MatchString(name) {
				continue
			}
			if fp.mode&unix.S_IFMT == unix.S_IFLNK {
				return ErrStateChanged
			}
			s.count++
			if fp.directory() {
				if err := legacyDir(ctx, dir, name, fp, func(fd int) error { return s.entries(ctx, fd, false) }); err != nil {
					return err
				}
			}
		}
		if err := legacyTime(&s.legacyObservation, fp); err != nil {
			return err
		}
	}
	// Empty names cannot be directory entries. Delimit each level explicitly.
	fingerprintName(s.stream, "", fingerprint{})
	return canceled(ctx)
}

func legacyNames(ctx context.Context, dir, limit int) ([]string, error) {
	if e := canceled(ctx); e != nil {
		return nil, e
	}
	fd, e := native(ctx).openat(dir, ".", dirFlags, 0)
	if e != nil {
		return nil, nativeFailure(ctx, ErrStateChanged, e)
	}
	f := os.NewFile(uintptr(fd), "directory")
	entries, e := f.Readdirnames(limit + 1)
	ce := f.Close()
	if e != nil && e != io.EOF {
		return nil, nativeFailure(ctx, ErrStateChanged, e)
	}
	if ce != nil || len(entries) > limit {
		return nil, ErrStateChanged
	}
	return entries, canceled(ctx)
}

func legacyTime(out *legacyObservation, fp fingerprint) error {
	if fp.mtimeSec > math.MaxInt64/1000000000 || fp.mtimeSec < math.MinInt64/1000000000 || fp.mtimeNano < 0 || fp.mtimeNano >= 1e9 || fp.mtimeSec == math.MaxInt64/1000000000 && fp.mtimeNano > math.MaxInt64%1000000000 {
		return ErrStateChanged
	}
	n := fp.mtimeSec*1e9 + fp.mtimeNano
	if n > out.newest {
		out.newest = n
	}
	return nil
}
