package fence

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNothingOutsideTheApprovalIsRead(t *testing.T) {
	f := fenced(t)
	secret := filepath.Join(f.other, "secret")
	put(t, filepath.Join(f.base, "state", "key"), "outside-secret\n", 0o600)
	if err := os.Symlink(secret, filepath.Join(f.work, "link")); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{
		"sibling":     "cat " + secret,
		"relative":    "cat ../other/secret",
		"listing":     "ls ../other",
		"link":        "cat link",
		"state":       "cat ../state/key",
		"environment": "tr '\\0' '\\n' < /proc/" + strconv.Itoa(os.Getpid()) + "/environ",
		"parent":      "tr '\\0' '\\n' < /proc/$PPID/cmdline",
		"root":        "ls /",
		"etc":         "cat /etc/hostname",
	} {
		result, stdout, stderr := f.run(t, script)
		complete(t, result)
		if code(result) == 0 || stdout != "" {
			t.Errorf("%s: read %q %q", name, stdout, stderr)
		}
		if result, stdout, stderr = f.run(t, script, noFiles); code(result) != 0 || stdout == "" {
			t.Errorf("%s: the test would not notice: %d %q %q", name, code(result), stdout, stderr)
		}
	}
}

func TestNothingOutsideTheApprovalIsWritten(t *testing.T) {
	secret := "other/secret"
	for name, script := range map[string]string{
		"direct":       "echo changed > ../other/secret",
		"new file":     "echo x > ../other/new",
		"symlink":      "ln -s ../other/secret link && echo changed > link",
		"dir symlink":  "ln -s ../other link && echo changed > link/secret",
		"hard link in": "ln ../other/secret hard && echo changed > hard",
		"move in":      "mv ../other/secret here && echo changed > here",
		"move out":     "mv inside ../other/new",
		"link out":     "ln inside ../other/new",
		"remove":       "rm -f ../other/secret",
		"truncate":     "truncate -s 0 ../other/secret",
	} {
		check := func(without ...string) (changed bool, exit int) {
			f := fenced(t)
			result, _, _ := f.run(t, script, without...)
			complete(t, result)
			raw, err := os.ReadFile(filepath.Join(f.base, secret))
			_, created := os.Lstat(filepath.Join(f.other, "new"))
			return err != nil || string(raw) != "outside-secret\n" || created == nil, code(result)
		}
		if changed, exit := check(); changed || exit == 0 {
			t.Errorf("%s: changed=%v exit=%d", name, changed, exit)
		}
		if changed, exit := check(noFiles); !changed || exit != 0 {
			t.Errorf("%s: the test would not notice: changed=%v exit=%d", name, changed, exit)
		}
	}
}

func TestAReadApprovalWritesOnlyTheScratch(t *testing.T) {
	f := fenced(t)
	f.plan.Roots[0].Access = Read
	result, stdout, stderr := f.run(t, "echo a > new; echo b >> inside; mkdir d; rm inside; cat inside; echo t > "+f.plan.Scratch.Path+"/x && cat "+f.plan.Scratch.Path+"/x")
	complete(t, result)
	if stdout != "inside-text\nt\n" {
		t.Fatalf("%q %q", stdout, stderr)
	}
	if entries, err := os.ReadDir(f.work); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	// The private directory holds data, never programs.
	result, _, _ = f.run(t, "printf '#!/bin/sh\\n' > "+f.plan.Scratch.Path+"/tool; chmod 700 "+f.plan.Scratch.Path+"/tool; "+f.plan.Scratch.Path+"/tool")
	if code(result) != 126 {
		t.Fatal(code(result))
	}
}

func TestAnotherObjectAtAnApprovedPathIsRefused(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*testing.T, *fixture)
		reason string
	}{
		"replaced root": {func(t *testing.T, f *fixture) { swap(t, f.work) }, Workspace},
		"linked root": {func(t *testing.T, f *fixture) {
			if err := errors.Join(os.Rename(f.work, f.work+"-old"), os.Symlink(f.work+"-old", f.work)); err != nil {
				t.Fatal(err)
			}
		}, Workspace},
		"replaced scratch": {func(t *testing.T, f *fixture) { swap(t, f.plan.Scratch.Path) }, Directory},
		"open scratch": {func(t *testing.T, f *fixture) {
			if err := os.Chmod(f.plan.Scratch.Path, 0o755); err != nil {
				t.Fatal(err)
			}
		}, Directory},
		"linked cwd": {func(t *testing.T, f *fixture) {
			if err := os.Symlink(".", filepath.Join(f.work, "here")); err != nil {
				t.Fatal(err)
			}
			f.plan.Cwd = filepath.Join(f.work, "here")
		}, Cwd},
		"missing cwd":     {func(_ *testing.T, f *fixture) { f.plan.Cwd = filepath.Join(f.work, "gone") }, Cwd},
		"another program": {func(_ *testing.T, f *fixture) { f.plan.Executable.SHA256 = strings.Repeat("a", 64) }, Executable},
		"own program": {func(t *testing.T, f *fixture) {
			f.withProbe(t)
			f.plan.Executable.Path = f.probe
		}, Executable},
		"shield under a link": {func(t *testing.T, f *fixture) {
			if err := os.Mkdir(filepath.Join(f.work, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(f.work, "state"), filepath.Join(f.base, "alias")); err != nil {
				t.Fatal(err)
			}
			f.plan.Shields[0].Path = filepath.Join(f.base, "alias")
		}, Confined},
		"shield is the root": {func(t *testing.T, f *fixture) {
			f.plan.Shields[0].Path = filepath.Join(f.base, "not-there", "state")
			f.plan.Roots = append(f.plan.Roots, identified(t, f.base, Read))
			f.plan.Roots[1].Path = f.other
		}, Confined},
	} {
		f := fenced(t)
		test.change(t, f)
		p, _, _, err := f.start(t, "touch ran")
		var refused *Refusal
		if p != nil || !errors.As(err, &refused) || refused.Reason != test.reason {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func swap(t *testing.T, path string) {
	t.Helper()
	if err := errors.Join(os.Rename(path, path+"-old"), os.Mkdir(path, 0o700)); err != nil {
		t.Fatal(err)
	}
}

func TestMeasuredRefusesAProgramOthersMayChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tool")
	put(t, path, "x", 0o755)
	fd, err := unix.Open(path, unix.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if os.Geteuid() != 0 {
		if digest, err := measured(fd); err == nil {
			t.Fatal("a program of this user was trusted", digest)
		}
	}
}
