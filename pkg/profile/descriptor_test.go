//go:build darwin || linux

package profile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// realProfile builds a selected profile root with the three private children
// under this system's qualifiable base. Qualification refuses a world-writable
// or foreign ancestor, which unqualifiable reports.
func realProfile(t *testing.T) Binding {
	t.Helper()
	base, err := filepath.EvalSymlinks(profileBase(t))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "selected")
	for _, dir := range []string{root, filepath.Join(root, "computer"), filepath.Join(root, "chat"), filepath.Join(root, "task")} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	var stat unix.Stat_t
	if err := unix.Stat(root, &stat); err != nil {
		t.Fatal(err)
	}
	return Binding{ProfileID: "Selected/profile:One", Root: root, Device: uint64(stat.Dev), Inode: stat.Ino}
}

func qualifyReal(t *testing.T, binding Binding) *Qualified {
	t.Helper()
	q, err := Qualify(binding)
	var failure *Failure
	if errors.As(err, &failure) && failure.Code == Refused {
		unqualifiable(t, err)
	}
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestProfileNativeQualifiesAndDuplicatesTheRetainedComputerDescriptor(t *testing.T) {
	binding := realProfile(t)
	q := qualifyReal(t, binding)
	computer, chat, err := q.Roots()
	if err != nil || computer.Path != filepath.Join(binding.Root, "computer") || chat.Path != filepath.Join(binding.Root, "chat") ||
		computer.ProfileID != binding.ProfileID || computer.Mode != 0700 || computer.OwnerUID != uint32(os.Geteuid()) {
		t.Fatalf("roots mismatch: %+v %+v %v", computer, chat, err)
	}
	task, err := q.TaskRoot()
	if err != nil || task.Path != filepath.Join(binding.Root, "task") || task.Inode == computer.Inode || task.Inode == chat.Inode {
		t.Fatalf("task root mismatch: %+v %v", task, err)
	}
	fd, root, err := q.DuplicateComputer()
	if err != nil || root != computer {
		t.Fatalf("duplicate mismatch: %d %+v %v", fd, root, err)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Ino != computer.Inode {
		t.Fatalf("duplicate is not the retained Computer directory: %v", err)
	}
	if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("duplicate must be close-on-exec: %v %v", flags, err)
	}
	if err := unix.Close(fd); err != nil {
		t.Fatal(err)
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	fd, root, err = q.DuplicateComputer()
	requireProfileFailure(t, err, Unavailable)
	if fd != -1 || root != (Root{}) {
		t.Fatal("closed qualification duplicated a descriptor")
	}
}

func TestProfileNativeRefusesChangedPermissionsAndStaysFailed(t *testing.T) {
	binding := realProfile(t)
	q := qualifyReal(t, binding)
	if err := os.Chmod(filepath.Join(binding.Root, "chat"), 0755); err != nil {
		t.Fatal(err)
	}
	_, _, first := q.Roots()
	requireProfileFailure(t, first, Refused)
	if err := os.Chmod(filepath.Join(binding.Root, "chat"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, next := q.Roots(); next != first {
		t.Fatal("failure recovered after the directory was restored")
	}
	fd, _, err := q.DuplicateComputer()
	if fd != -1 {
		t.Fatal("failed qualification duplicated a descriptor")
	}
	requireProfileFailure(t, err, Refused)
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestProfileNativeRefusesWrongIdentityAndMissingChildren(t *testing.T) {
	binding := realProfile(t)
	wrong := binding
	wrong.Inode++
	q, err := Qualify(wrong)
	if q != nil {
		t.Fatal("wrong root identity qualified")
	}
	requireProfileFailure(t, err, Refused)
	if err := os.Remove(filepath.Join(binding.Root, "task")); err != nil {
		t.Fatal(err)
	}
	q, err = Qualify(binding)
	if q != nil {
		t.Fatal("missing task child qualified")
	}
	requireProfileFailure(t, err, Unavailable)
}

func TestProfileNativeBoundaryClassifiesIOFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want Code
	}{
		{unix.ELOOP, Refused}, {unix.ENOTDIR, Refused}, {unix.EACCES, Refused}, {unix.EPERM, Refused},
		{unix.ENOENT, Unavailable}, {unix.EINTR, Unavailable}, {unix.EMFILE, Unavailable},
	} {
		requireProfileFailure(t, IOFailure(tc.err), tc.want)
	}
	if IOFailure(nil) != nil {
		t.Fatal("nil error classified as failure")
	}
	if OpenFlags&unix.O_NOFOLLOW == 0 || OpenFlags&unix.O_DIRECTORY == 0 || OpenFlags&(unix.O_WRONLY|unix.O_RDWR|unix.O_CREAT|unix.O_TRUNC) != 0 {
		t.Fatalf("open flags are not read-only, no-follow and directory-only: %#x", OpenFlags)
	}
}

func TestProfileNativeStatsClosesAndSpellsPhysicalPath(t *testing.T) {
	binding := realProfile(t)
	native := Native{}
	fd, err := native.OpenRoot()
	if err != nil {
		t.Fatal(err)
	}
	child, err := native.OpenDirectory(fd, binding.Root[1:])
	if err != nil {
		t.Fatalf("descriptor-relative open of the selected root: %v", err)
	}
	spelled, err := native.PhysicalPath(child)
	if err != nil || spelled != binding.Root {
		t.Fatalf("physical path %q: %v", spelled, err)
	}
	opened, err := native.Stat(child)
	named, namedErr := native.StatEntry(fd, binding.Root[1:])
	if err != nil || namedErr != nil || opened != named || opened.Device != binding.Device || opened.Inode != binding.Inode || !Same(opened, named) {
		t.Fatalf("stat mismatch: %+v %+v %v %v", opened, named, err, namedErr)
	}
	if rootMeta, err := native.StatRoot(); err != nil || rootMeta.Mode&0170000 != DirectoryType {
		t.Fatalf("root stat: %+v %v", rootMeta, err)
	}
	if native.Uid() != uint32(os.Geteuid()) {
		t.Fatal("effective uid mismatch")
	}
	if err := native.Close(child); err != nil {
		t.Fatal(err)
	}
	if _, err := native.Stat(child); err == nil {
		t.Fatal("closed descriptor still stats")
	}
	requireProfileFailure(t, native.Close(child), CleanupUnknown)
	if err := native.Close(fd); err != nil {
		t.Fatal(err)
	}
	if _, err := native.OpenDirectory(-1, "missing"); err == nil {
		t.Fatal("open through an invalid parent succeeded")
	}
}

// pristine qualifies the untouched profile once, so a later refusal can only
// come from the mutation the row applies, never from the host's temp ancestors.
func pristine(t *testing.T, binding Binding) {
	t.Helper()
	qualifyReal(t, binding).Close()
}

func requireNone(t *testing.T, q *Qualified, err error, code Code) {
	t.Helper()
	if q != nil {
		q.Close()
		t.Fatalf("expected %s; the mutated profile qualified", code)
	}
	requireProfileFailure(t, err, code)
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestProfileNativeQualifyPinsEveryRefusalBranch(t *testing.T) {
	type row struct {
		name   string
		code   Code
		mutate func(t *testing.T, b *Binding)
	}
	rows := []row{
		{"binding device", Refused, func(t *testing.T, b *Binding) { b.Device++ }},
		{"binding inode", Refused, func(t *testing.T, b *Binding) { b.Inode++ }},
		{"root group readable", Refused, func(t *testing.T, b *Binding) { chmod(t, b.Root, 0750) }},
		{"root world readable", Refused, func(t *testing.T, b *Binding) { chmod(t, b.Root, 0705) }},
		{"root sticky", Refused, func(t *testing.T, b *Binding) { chmod(t, b.Root, os.ModeSticky|0700) }},
		{"root setgid", Refused, func(t *testing.T, b *Binding) { chmod(t, b.Root, os.ModeSetgid|0700) }},
		{"root read only", Refused, func(t *testing.T, b *Binding) { chmod(t, b.Root, 0500) }},
		{"ancestor group writable", Refused, func(t *testing.T, b *Binding) { chmod(t, filepath.Dir(b.Root), 0770) }},
		{"ancestor world writable", Refused, func(t *testing.T, b *Binding) { chmod(t, filepath.Dir(b.Root), 0707) }},
		{"ancestor sticky", Refused, func(t *testing.T, b *Binding) { chmod(t, filepath.Dir(b.Root), os.ModeSticky|0755) }},
		{"root replaced by symlink", Refused, func(t *testing.T, b *Binding) {
			real := b.Root + ".real"
			if err := os.Rename(b.Root, real); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, b.Root); err != nil {
				t.Fatal(err)
			}
		}},
		{"ancestor replaced by symlink", Refused, func(t *testing.T, b *Binding) {
			outer := filepath.Dir(b.Root)
			if err := os.Rename(outer, outer+".real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outer+".real", outer); err != nil {
				t.Fatal(err)
			}
		}},
		{"root is a file", Refused, func(t *testing.T, b *Binding) {
			if err := os.RemoveAll(b.Root); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.Root, nil, 0600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, name := range []string{"computer", "chat", "task"} {
		name := name
		rows = append(rows,
			row{name + " group readable", Refused, func(t *testing.T, b *Binding) { chmod(t, filepath.Join(b.Root, name), 0750) }},
			row{name + " world accessible", Refused, func(t *testing.T, b *Binding) { chmod(t, filepath.Join(b.Root, name), 0707) }},
			row{name + " sticky", Refused, func(t *testing.T, b *Binding) { chmod(t, filepath.Join(b.Root, name), os.ModeSticky|0700) }},
			row{name + " symlink", Refused, func(t *testing.T, b *Binding) {
				path := filepath.Join(b.Root, name)
				other := filepath.Join(b.Root, "other-"+name)
				if err := os.Rename(path, other); err != nil {
					t.Fatal(err)
				}
				chmod(t, other, 0700)
				if err := os.Symlink(other, path); err != nil {
					t.Fatal(err)
				}
			}},
			row{name + " regular file", Refused, func(t *testing.T, b *Binding) {
				path := filepath.Join(b.Root, name)
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}},
			row{name + " missing", Unavailable, func(t *testing.T, b *Binding) {
				if err := os.Remove(filepath.Join(b.Root, name)); err != nil {
					t.Fatal(err)
				}
			}},
		)
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			binding := realProfile(t)
			pristine(t, binding)
			mutated := binding
			tc.mutate(t, &mutated)
			t.Cleanup(func() {
				// Let t.TempDir remove what a row made unreadable.
				for _, dir := range []string{filepath.Dir(binding.Root), binding.Root} {
					os.Chmod(dir, 0700)
				}
			})
			q, err := Qualify(mutated)
			requireNone(t, q, err, tc.code)
		})
	}
}

func TestProfileNativeContinuityPinsEveryDriftBranch(t *testing.T) {
	type row struct {
		name   string
		code   Code
		mutate func(t *testing.T, b Binding)
	}
	rows := []row{
		{"root permissions", Refused, func(t *testing.T, b Binding) { chmod(t, b.Root, 0750) }},
		{"ancestor writable", Refused, func(t *testing.T, b Binding) { chmod(t, filepath.Dir(b.Root), 0777) }},
		{"root replaced by a lookalike", Refused, func(t *testing.T, b Binding) {
			if err := os.Rename(b.Root, b.Root+".old"); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{b.Root, filepath.Join(b.Root, "computer"), filepath.Join(b.Root, "chat"), filepath.Join(b.Root, "task")} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
				chmod(t, dir, 0700)
			}
		}},
		{"root renamed away", Refused, func(t *testing.T, b Binding) {
			if err := os.Rename(b.Root, b.Root+".old"); err != nil {
				t.Fatal(err)
			}
		}},
		{"ancestor renamed away", Refused, func(t *testing.T, b Binding) {
			outer := filepath.Dir(b.Root)
			if err := os.Rename(outer, outer+".old"); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, name := range []string{"computer", "chat", "task"} {
		name := name
		rows = append(rows,
			row{name + " permissions", Refused, func(t *testing.T, b Binding) { chmod(t, filepath.Join(b.Root, name), 0755) }},
			row{name + " replaced", Refused, func(t *testing.T, b Binding) {
				path := filepath.Join(b.Root, name)
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				chmod(t, path, 0700)
			}},
			row{name + " renamed away", Refused, func(t *testing.T, b Binding) {
				path := filepath.Join(b.Root, name)
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
			}},
			row{name + " removed", Unavailable, func(t *testing.T, b Binding) {
				if err := os.Remove(filepath.Join(b.Root, name)); err != nil {
					t.Fatal(err)
				}
			}},
		)
	}
	for _, tc := range rows {
		t.Run(tc.name, func(t *testing.T) {
			binding := realProfile(t)
			q := qualifyReal(t, binding)
			t.Cleanup(func() {
				q.Close()
				for _, dir := range []string{filepath.Dir(binding.Root), binding.Root} {
					os.Chmod(dir, 0700)
				}
			})
			tc.mutate(t, binding)
			// Every borrowing path rechecks the whole chain and reports the same
			// classification, with no root and no descriptor on failure.
			computer, chat, err := q.Roots()
			requireProfileFailure(t, err, tc.code)
			if computer != (Root{}) || chat != (Root{}) {
				t.Fatal("drifted profile returned roots")
			}
			task, taskErr := q.TaskRoot()
			requireProfileFailure(t, taskErr, tc.code)
			if task != (Root{}) {
				t.Fatal("drifted profile returned the task root")
			}
			fd, root, dupErr := q.DuplicateComputer()
			requireProfileFailure(t, dupErr, tc.code)
			if fd != -1 || root != (Root{}) {
				if fd >= 0 {
					unix.Close(fd)
				}
				t.Fatalf("drifted profile duplicated a descriptor: %d %+v", fd, root)
			}
			if err := q.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestProfileNativeDuplicateComputerRefusesWithoutADescriptor(t *testing.T) {
	for _, q := range []*Qualified{nil, {}} {
		fd, root, err := q.DuplicateComputer()
		requireProfileFailure(t, err, Unavailable)
		if fd != -1 || root != (Root{}) {
			t.Fatal("empty qualification duplicated a descriptor")
		}
	}
	// A double is never the production native port, so it cannot lend out a
	// descriptor, even when the chain itself is intact.
	d, binding := newProfileDouble()
	q, err := qualify(binding, d)
	if err != nil {
		t.Fatal(err)
	}
	fd, root, err := q.DuplicateComputer()
	requireProfileFailure(t, err, Unsupported)
	if fd != -1 || root != (Root{}) {
		t.Fatal("non-native port duplicated a descriptor")
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	requireExactProfileCleanup(t, d)
}

func TestProfileNativeFailedQualificationReleasesItsDescriptors(t *testing.T) {
	binding := realProfile(t)
	pristine(t, binding)
	open := func() int {
		n := 0
		for fd := 3; fd < 256; fd++ {
			if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
				n++
			}
		}
		return n
	}
	before := open()
	binding.Inode++
	for i := 0; i < 8; i++ {
		q, err := Qualify(binding)
		requireNone(t, q, err, Refused)
	}
	if after := open(); after != before {
		t.Fatalf("refused qualifications leaked descriptors: %d -> %d", before, after)
	}
}

// The named entry is compared with the opened directory, so a link must be
// reported as itself and never as its target.
func TestProfileNativeStatsALinkAsItself(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(dir, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	named, err := Native{}.StatEntry(int(held.Fd()), "link")
	if err != nil || named.Mode&unix.S_IFMT != unix.S_IFLNK {
		t.Fatalf("link stat: %+v %v", named, err)
	}
}
