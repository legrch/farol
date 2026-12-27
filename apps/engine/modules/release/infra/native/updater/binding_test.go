//go:build darwin || linux

package updater

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

const bindingV1 = `{"schema":"farol-native-profile/1","profileId":"test","computerId":"computer"}`
const bindingV2 = `{"schema":"farol-native-profile/2","profileId":"test","computerId":"computer"}`

func bindingFixture(t *testing.T, data string) (profile.Binding, string) {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(parent, "go-core")
	requireBindingSetup(t, os.Mkdir(root, 0700))
	marker := filepath.Join(root, "profile.json")
	requireBindingSetup(t, os.WriteFile(marker, []byte(data), 0600))
	var stat unix.Stat_t
	requireBindingSetup(t, unix.Stat(root, &stat))
	return profile.Binding{ProfileID: "test", Root: root, Device: uint64(stat.Dev), Inode: stat.Ino}, marker
}

func requireBindingSetup(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func hostMarker(t *testing.T, path string) string {
	t.Helper()
	var st unix.Stat_t
	requireBindingSetup(t, unix.Stat(path, &st))
	data, err := os.ReadFile(path)
	requireBindingSetup(t, err)
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "farol.profile-marker/1\n%d\n%d\n%s", st.Dev, st.Ino, data)))
}

func TestProfileMarkerBeforePin(t *testing.T) {
	for _, change := range []string{"same bytes", "different computer", "whitespace", "unchanged"} {
		t.Run(change, func(t *testing.T) {
			b, marker := bindingFixture(t, bindingV1)
			expected := hostMarker(t, marker)
			switch change {
			case "same bytes":
				requireBindingSetup(t, os.WriteFile(marker+".new", []byte(bindingV1), 0600))
				requireBindingSetup(t, os.Rename(marker+".new", marker))
			case "different computer":
				requireBindingSetup(t, os.WriteFile(marker, []byte(strings.Replace(bindingV1, `"computer"`, `"another1"`, 1)), 0600))
			case "whitespace":
				requireBindingSetup(t, os.WriteFile(marker, []byte(bindingV1+" "), 0600))
			}
			w, err := pinProfileBinding(t.Context(), b)
			requireBindingSetup(t, err)
			defer w.Close()
			if w.matchesHost("") || w.matchesHost(expected) != (change == "unchanged") {
				t.Fatal("wrong host marker comparison")
			}
		})
	}
}

func TestPinProfileBinding(t *testing.T) {
	for name, data := range map[string]string{
		"v1":    bindingV1,
		"v2":    bindingV2,
		"limit": bindingV2 + strings.Repeat(" ", 4096-len(bindingV2)),
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := bindingFixture(t, data)
			w, err := pinProfileBinding(t.Context(), b)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := w.Check(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if err := w.Check(t.Context()); err == nil {
				t.Fatal("closed witness remained valid")
			}
		})
	}
}

func TestPinProfileBindingRejectsInvalidMarker(t *testing.T) {
	for name, data := range map[string]string{
		"unknown schema":  strings.Replace(bindingV1, "/1", "/3", 1),
		"other profile":   strings.Replace(bindingV1, "test", "other", 1),
		"empty computer":  strings.Replace(bindingV1, `"computer"`, `""`, 1),
		"extra field":     `{"extra":true,` + bindingV1[1:],
		"duplicate field": `{"profileId":"test",` + bindingV1[1:],
		"oversize":        bindingV2 + strings.Repeat(" ", 4097-len(bindingV2)),
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := bindingFixture(t, data)
			rejectProfilePin(t, t.Context(), b)
		})
	}
}

func rejectProfilePin(t *testing.T, ctx context.Context, b profile.Binding) {
	t.Helper()
	w, err := pinProfileBinding(ctx, b)
	if w != nil {
		_ = w.Close()
		t.Fatal("unexpected witness")
	}
	if err == nil {
		t.Fatal("invalid binding accepted")
	}
}

func TestPinProfileBindingRejectsWrongRootOrIdentity(t *testing.T) {
	b, _ := bindingFixture(t, bindingV2)
	wrong := b
	wrong.Device++
	rejectProfilePin(t, t.Context(), wrong)
	wrong = b
	wrong.Inode++
	rejectProfilePin(t, t.Context(), wrong)
	wrong = b
	wrong.ProfileID = "another"
	rejectProfilePin(t, t.Context(), wrong)
	wrong = b
	wrong.Root = filepath.Join(filepath.Dir(b.Root), "other")
	requireBindingSetup(t, os.Rename(b.Root, wrong.Root))
	rejectProfilePin(t, t.Context(), wrong)
	requireBindingSetup(t, os.Symlink(wrong.Root, b.Root))
	rejectProfilePin(t, t.Context(), b)
}

func TestPinProfileBindingRejectsMutation(t *testing.T) {
	for _, fault := range []string{"same bytes", "changed computer", "marker renamed", "root renamed", "root mode", "marker mode", "symlink", "hard link"} {
		t.Run(fault, func(t *testing.T) {
			b, marker := bindingFixture(t, bindingV2)
			w, err := pinProfileBinding(t.Context(), b)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			other := marker + ".other"
			switch fault {
			case "same bytes":
				requireBindingSetup(t, os.WriteFile(other, []byte(bindingV2), 0600))
				requireBindingSetup(t, os.Rename(other, marker))
			case "changed computer":
				data := strings.Replace(bindingV2, `"computer"`, `"another1"`, 1)
				requireBindingSetup(t, os.WriteFile(marker, []byte(data), 0600))
			case "marker renamed":
				requireBindingSetup(t, os.Rename(marker, other))
			case "root renamed":
				requireBindingSetup(t, os.Rename(b.Root, b.Root+".other"))
			case "root mode":
				requireBindingSetup(t, os.Chmod(b.Root, 0750))
			case "marker mode":
				requireBindingSetup(t, os.Chmod(marker, 0640))
			case "symlink":
				requireBindingSetup(t, os.Rename(marker, other))
				requireBindingSetup(t, os.Symlink(other, marker))
			case "hard link":
				requireBindingSetup(t, os.Link(marker, other))
			}
			if err := w.Check(t.Context()); err == nil {
				t.Fatal("witness survived changed binding")
			}
			switch fault {
			case "same bytes", "changed computer":
				// A fresh pin may accept a valid new marker. The old witness may not.
			case "marker mode":
				rejectProfilePin(t, t.Context(), b)
				requireBindingSetup(t, os.Chmod(marker, 0600))
				if err := w.Check(t.Context()); err == nil {
					t.Fatal("restoring permissions revived a failed witness")
				}
			default:
				rejectProfilePin(t, t.Context(), b)
			}
		})
	}
}

func TestPinProfileBindingCancellation(t *testing.T) {
	b, _ := bindingFixture(t, bindingV1)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rejectProfilePin(t, ctx, b)
	w, err := pinProfileBinding(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.Check(ctx); err == nil {
		t.Fatal("canceled check succeeded")
	}
	if err := w.Check(t.Context()); err == nil {
		t.Fatal("failed witness became valid again")
	}
}

// Exercise the actual parent walk, profile qualification, lifetime callback,
// promotion and slot locks, and request/acknowledgement pipes. The lifetime
// service, Computer drain and helper process are doubles.
func TestLocalMarkerAcrossClaimAndAcknowledgement(t *testing.T) {
	// The production profile walk rejects shared writable ancestors such as
	// /tmp. Prefer the runner's private temporary area when supplied.
	if dir := os.Getenv("RUNNER_TEMP"); filepath.IsAbs(dir) {
		t.Setenv("TMPDIR", dir)
	}
	for _, stage := range []string{"unchanged", "before pin", "computer before pin", "claim", "ack"} {
		t.Run(stage, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			requireBindingSetup(t, err)
			for parent := home; ; parent = filepath.Dir(parent) {
				var st unix.Stat_t
				requireBindingSetup(t, unix.Lstat(parent, &st))
				if st.Mode&07022 != 0 || st.Uid != 0 && int(st.Uid) != os.Geteuid() {
					t.Skip("host temporary directory ancestry does not permit the physical profile walk")
				}
				if parent == "/" {
					break
				}
			}
			user := filepath.Join(home, "Library/Application Support/io.github.legrch.farol")
			state := filepath.Join(user, "farol-state")
			root := filepath.Join(state, "go-core")
			for _, path := range []string{filepath.Join(home, "Applications"), filepath.Join(user, "installed-updates"), filepath.Join(root, "computer"), filepath.Join(root, "chat"), filepath.Join(root, "task")} {
				requireBindingSetup(t, os.MkdirAll(path, 0700))
			}
			var st unix.Stat_t
			requireBindingSetup(t, unix.Stat(root, &st))
			b := profile.Binding{Root: root, ProfileID: "test", Device: uint64(st.Dev), Inode: st.Ino}
			marker := filepath.Join(root, "profile.json")
			requireBindingSetup(t, os.WriteFile(marker, []byte(bindingV2), 0600))
			requireBindingSetup(t, os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600))
			replace := func() {
				requireBindingSetup(t, os.WriteFile(marker+".new", []byte(bindingV2), 0600))
				requireBindingSetup(t, os.Rename(marker+".new", marker))
			}
			lifetime := &lifetimeFixture{}
			drain := &drainFixture{}
			claims, drains, entries, starts, acks := 0, 0, 0, 0, 0
			computer := ""
			expected := hostMarker(t, marker)
			switch stage {
			case "before pin":
				replace()
			case "computer before pin":
				requireBindingSetup(t, os.WriteFile(marker, []byte(strings.Replace(bindingV2, `"computer"`, `"another1"`, 1)), 0600))
			}
			i := NewInitiator(expected, func(_ context.Context, path string) (ProfileClaim, error) {
				claims++
				if path != filepath.Join(root, "computer") {
					t.Fatal("crossed computer root")
				}
				if stage == "claim" {
					replace()
				}
				return lifetime, nil
			}, func(profile.Binding) error { return nil }, func(id string) handoff.WorkReaders {
				computer = id
				return handoff.WorkReaders{}
			}, func(_ context.Context, path string, current func() error) (ComputerDrain, error) {
				drains++
				if path != state || current() != nil {
					t.Fatal("wrong drain")
				}
				return drain, nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var continuation, request *os.File
			copyFD := func(original *os.File) *os.File {
				fd, err := unix.FcntlInt(original.Fd(), unix.F_DUPFD_CLOEXEC, 3)
				requireBindingSetup(t, err)
				borrowed := os.NewFile(uintptr(fd), "helper pipe")
				t.Cleanup(func() { _ = borrowed.Close() })
				return borrowed
			}
			err = i.Local(ctx, home, "legacy", b, func(active context.Context, o *LocalOwners) error {
				entries++
				if computer != "computer" || lifetime.closed != 0 || drain.closed != 0 {
					t.Fatal("not held or wrong computer", computer)
				}
				lease, err := o.LeaseIdentity(active)
				requireBindingSetup(t, err)
				x := localExchange{owners: o, start: func(_ context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
					starts++
					request, continuation = copyFD(files[0]), copyFD(files[3])
					_, err := files[1].Write([]byte("ack"))
					return release.HelperSelfIdentity{PID: 45, ProcessStart: "fixture"}, err
				}}
				return x.Exchange(active, []byte("apply"), lease, release.Build{}, func(context.Context) error { return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil }, func(_ context.Context, _ release.HelperSelfIdentity, ack []byte) ([]byte, error) {
					acks++
					if string(ack) != "ack" {
						t.Fatal("missing acknowledgement")
					}
					if stage == "ack" {
						replace()
					}
					return []byte("continue"), nil
				})
			})
			if stage == "before pin" || stage == "computer before pin" {
				if err == nil || claims+drains+entries+starts+acks != 0 || computer != "" {
					t.Fatal("marker changed between supervisor and owner")
				}
				return
			}
			if claims != 1 || lifetime.closed != 1 || (err == nil) != (stage == "unchanged") {
				t.Fatal(stage, err, claims, lifetime.closed)
			}
			if stage == "claim" {
				if drains+entries+starts+acks != 0 || computer != "" {
					t.Fatal("changed marker reached drain")
				}
				return
			}
			if drains != 1 || drain.closed != 1 || entries != 1 || starts != 1 || acks != 1 {
				t.Fatal(drains, drain.closed, entries, starts, acks)
			}
			data, err := io.ReadAll(request)
			if err != nil || string(data) != "apply" {
				t.Fatal("missing request", err)
			}
			frame, err := io.ReadAll(continuation)
			if err != nil || stage == "ack" && len(frame) != 0 || stage == "unchanged" && string(frame) != "continue" {
				t.Fatal("wrong continuation", err, string(frame))
			}
		})
	}
}
