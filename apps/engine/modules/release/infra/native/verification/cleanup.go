//go:build unix

package verification

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
)

const scanLimit = 65_536

// errTooMany is a folder that was not read to its end.
var errTooMany = errors.New("too many entries")

// scan is one cleanup.
type scan struct {
	*Extractions
	ctx    context.Context
	path   string
	report lease.Report
}

// found is one extraction, looked at but not judged.
type found struct {
	folder   *folder
	modified int64
	lease    *lease.Lease
	cause    lease.Cause
}

// Cleanup removes the extractions of ended processes. An extraction goes only if
// it is a private folder of this user directly in the update root or in the folder
// of a download, its lease can be read and holds together, and its owner and every
// child it names have ended. Whatever cannot be shown stays, with the cause.
func (e *Extractions) Cleanup(ctx context.Context, root string) lease.Report {
	s := &scan{Extractions: e, ctx: ctx, path: root}
	top, err := s.discover(root)
	if err != nil {
		s.report.Absent = errors.Is(err, unix.ENOENT)
		s.report.Skip(root)
		return s.report
	}
	defer top.close()
	s.report.Root = &top.place
	names, err := s.names(top)
	if err != nil {
		s.abandon(root, err)
		return s.report
	}
	parents := []*folder{top}
	for _, name := range names {
		if !lease.Parent(name) {
			continue
		}
		path := filepath.Join(root, name)
		parent, err := s.discover(path)
		if err != nil {
			s.report.Skip(path)
			continue
		}
		defer parent.close()
		parents = append(parents, parent)
	}
	for _, parent := range parents {
		above := []*folder{top}
		if parent != top {
			above = append(above, parent)
		}
		s.discovered(parent.path)
		if err := s.parent(above...); err != nil {
			s.abandon(parent.path, err)
		} else {
			s.report.Scanned = append(s.report.Scanned, parent.place)
		}
	}
	return s.report
}

// discover opens a folder that extractions may be in. One that was there and is
// gone at the next step was seen, so it is not absent.
func (s *scan) discover(path string) (*folder, error) {
	if _, err := inspect(path, false); err != nil {
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, errForeign) {
			s.fail(path, err)
		}
		return nil, err
	}
	f, err := openFolder(path, false)
	switch {
	case errors.Is(err, unix.ENOENT):
		return nil, errChanged
	case err != nil && !errors.Is(err, errForeign) && !errors.Is(err, errChanged):
		s.fail(path, err)
	}
	return f, err
}

// fail records a failure of the disk. The cleanup goes on: what was judged before
// it, and what is judged after, is not lost with it.
func (s *scan) fail(entry string, err error) {
	text := err.Error()
	var number unix.Errno
	if errors.As(err, &number) {
		text = unix.ErrnoName(number)
	}
	s.report.Faults = append(s.report.Faults, lease.Fault{Entry: entry, Error: text})
}

func (s *scan) keep(entry string, cause lease.Cause) {
	s.report.Kept = append(s.report.Kept, lease.Kept{Entry: entry, Cause: cause})
}

// abandon gives a folder up whole: nothing more is removed in it.
func (s *scan) abandon(path string, err error) {
	if !errors.Is(err, errChanged) {
		s.fail(path, err)
	}
	s.report.Skip(path)
}

// names lists the last of the folders while all of them are what they were.
func (s *scan) names(folders ...*folder) ([]string, error) {
	if err := unchanged(folders...); err != nil {
		return nil, err
	}
	file, err := folders[len(folders)-1].root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	names, err := s.system.list(file, scanLimit+1)
	switch {
	case err != nil && !ended(err):
		return nil, err
	case len(names) > scanLimit:
		return nil, errTooMany
	}
	return names, unchanged(folders...)
}

// parent judges and removes what is in the last of the folders.
func (s *scan) parent(folders ...*folder) error {
	names, err := s.names(folders...)
	if err != nil {
		return err
	}
	here := folders[len(folders)-1]
	var all []*found
	defer func() {
		for _, each := range all {
			each.folder.close()
		}
	}()
	// An extraction that may have an owner at work protects those without a lease
	// beside it, which name no owner at all.
	shielded := false
	for _, name := range names {
		if !strings.HasPrefix(name, lease.Prefix) {
			continue
		}
		if err := unchanged(folders...); err != nil {
			return err
		}
		each, cause, err := s.look(filepath.Join(here.path, name))
		if err != nil {
			return err
		}
		if cause != lease.None {
			s.keep(filepath.Join(here.path, name), cause)
			shielded = shielded || cause.Shields()
		}
		if each != nil {
			all = append(all, each)
		}
	}
	for _, each := range all {
		if each.lease != nil && each.cause == lease.None {
			each.cause = each.lease.Judge(s.liveness(each.lease))
		}
		shielded = shielded || each.cause.Shields()
	}
	removed := false
	for _, each := range all {
		if each.lease == nil && each.cause == lease.None {
			if s.vacate(each.folder, folders...) {
				s.report.Reclaimed = append(s.report.Reclaimed, each.folder.path)
				removed = true
				continue
			}
			each.cause = lease.JudgeLegacy(each.modified, s.now().UnixMilli(), shielded)
		}
		if each.cause != lease.None {
			s.keep(each.folder.path, each.cause)
			continue
		}
		gone, err := s.remove(each.folder, folders...)
		if err != nil {
			return err
		}
		if !gone {
			s.keep(each.folder.path, lease.NotRemoved)
			continue
		}
		s.report.Reclaimed = append(s.report.Reclaimed, each.folder.path)
		removed = true
	}
	if !removed {
		return nil
	}
	// A removal is durable only in a folder that is still this one.
	if err := unchanged(folders...); err != nil {
		return err
	}
	return s.system.sync(here.file)
}

// look opens one extraction and reads its lease. Without a folder to judge, the
// cause says why it stays; without either, it went away meanwhile. An error ends
// the folder it is in.
func (s *scan) look(path string) (*found, lease.Cause, error) {
	f, err := openFolder(path, true)
	switch {
	case errors.Is(err, errForeign) || errors.Is(err, unix.ENOENT):
		return nil, lease.Mismatched, nil
	case errors.Is(err, errChanged):
		return nil, lease.None, err
	case err != nil:
		s.fail(path, err)
		return nil, lease.NotInspected, nil
	}
	each := &found{folder: f}
	info, err := f.file.Stat()
	if err != nil {
		f.close()
		s.fail(path, err)
		return nil, lease.NotInspected, nil
	}
	each.modified = info.ModTime().UnixMilli()
	each.lease, each.cause = s.read(f)
	if err := unchanged(f); err != nil {
		f.close()
		var now unix.Stat_t
		switch {
		case errors.Is(unix.Lstat(path, &now), unix.ENOENT):
			// Nothing is left to judge or to keep.
			return nil, lease.None, nil
		case errors.Is(err, errChanged):
			return nil, lease.None, err
		}
		s.fail(path, err)
		return nil, lease.NotInspected, nil
	}
	return each, lease.None, nil
}

// read is the lease of an extraction. No lease and no cause is an extraction of an
// older release.
func (s *scan) read(f *folder) (*lease.Lease, lease.Cause) {
	if _, err := f.root.Lstat(lease.File); errors.Is(err, os.ErrNotExist) {
		return nil, lease.None
	}
	data, err := steady(f.root, lease.File, lease.MaxBytes, func(info unix.Stat_t) bool {
		return info.Nlink == 1 && int(info.Uid) == os.Getuid()
	})
	if err != nil {
		// A lease that is no lease is a fact about the entry. One that could not be
		// looked at leaves the cleanup unfinished as well.
		if !errors.Is(err, errFile) && !errors.Is(err, os.ErrNotExist) {
			s.fail(f.path, err)
		}
		return nil, lease.Unreadable
	}
	record, ok := lease.Decode(data)
	switch {
	case !ok:
		return nil, lease.Unreadable
	case !record.Consistent(s.path, s.now().UnixMilli()):
		return nil, lease.Untrusted
	}
	return &record, lease.None
}

func (s *scan) liveness(record *lease.Lease) func(lease.Child) lease.Liveness {
	zone, set := os.LookupEnv("TZ")
	same := set == (record.Zone != nil) && (!set || zone == *record.Zone)
	return func(child lease.Child) lease.Liveness {
		now, present, err := s.start(s.ctx, child.PID)
		is := child.Liveness(lease.Seen{Known: err == nil, Present: present, StartedAt: now.StartedAt}, same)
		if is == lease.Ended && child.PID == s.own {
			// This process is not over, whatever its start reads like.
			return lease.Unknown
		}
		return is
	}
}

// vacate removes an extraction that holds nothing, not even a lease. A kill leaves
// one before the first lease and after the last. Only the one owner of the profile
// cleans up, so nobody is about to write in it, and rmdir takes an empty folder
// only. Whatever hinders it leaves the folder to be judged as any other.
func (s *scan) vacate(f *folder, above ...*folder) bool {
	return unchanged(append(append([]*folder{}, above...), f)...) == nil &&
		s.system.rmdir(above[len(above)-1].root, filepath.Base(f.path)) == nil
}

// remove takes one extraction away. False says that it stayed, or that it could
// not be told; an error ends the folder it is in.
func (s *scan) remove(f *folder, above ...*folder) (bool, error) {
	err := s.empty(f, above...)
	if err == nil {
		return true, nil
	}
	changed := errors.Is(err, errChanged)
	if !changed && !errors.Is(err, unix.ENOENT) {
		s.fail(f.path, err)
		return false, nil
	}
	var now unix.Stat_t
	look := unix.Lstat(f.path, &now)
	switch {
	case errors.Is(look, unix.ENOENT):
		// Already gone is what the removal wanted, if this is where it was.
		if moved := unchanged(above...); moved != nil {
			return false, moved
		}
		return true, nil
	case changed:
		return false, err
	case look != nil:
		// Whether it is gone could not be told.
		s.fail(f.path, look)
	}
	return false, nil
}
