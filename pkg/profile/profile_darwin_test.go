//go:build darwin

package profile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// realProfile builds a selected profile root with the three private children
// under the test's temporary directory. Qualification refuses a world-writable
// or foreign ancestor, so a TMPDIR under such a directory skips the native rows.
func realProfile(t *testing.T) Binding {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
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
		t.Skipf("temporary directory ancestors are not qualifiable here: %v", err)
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
