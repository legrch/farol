//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
)

func TestLocateTheOnlyInstallation(t *testing.T) {
	home := t.TempDir()
	shared := filepath.Join(home, "shared")
	check := func(want string, code delivery.Code) {
		t.Helper()
		if got, err := locate(home, shared); got != want || codeOf(err) != code || (err == nil) != (code == "") {
			t.Fatal(got, err)
		}
	}
	check("", delivery.SourceChanged)
	requireBindingSetup(t, os.Mkdir(shared, 0700))
	check("shared", "")
	requireBindingSetup(t, os.MkdirAll(slotOf(home, "legacy"), 0700))
	check("", delivery.SlotAmbiguous)
	requireBindingSetup(t, os.Remove(shared))
	check("legacy", "")
}

// Only disposable directories participate. No installed application, executable
// or real archive is read by this test.
func selectedFixture(t *testing.T) *selected {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	requireBindingSetup(t, err)
	requireBindingSetup(t, os.Mkdir(filepath.Join(root, "temporary"), 0700))
	t.Setenv("TMPDIR", filepath.Join(root, "temporary"))
	for _, name := range []string{"support", "Applications/Farol.app", "package/Farol.app", "recovery"} {
		requireBindingSetup(t, os.MkdirAll(filepath.Join(root, name), 0700))
	}
	for _, name := range []string{"selection.zip", "artifact.json"} {
		requireBindingSetup(t, os.WriteFile(filepath.Join(root, name), []byte("test"), 0600))
	}
	return &selected{support: root + "/support", slot: slotOf(root, "legacy"), location: "legacy", shared: root + "/shared.app", LocalPackage: LocalPackage{Home: root, Installation: updater.Installation{
		AppPath: root + "/package/Farol.app", RecoveryParent: root + "/recovery", ArchivePath: root + "/selection.zip", ArtifactFile: root + "/artifact.json",
	}}, check: func(_ context.Context, path string, _ download.Archive) error {
		if data, err := os.ReadFile(path); err != nil || string(data) != "test" {
			return errors.Join(errors.New("changed"), err)
		}
		return nil
	}, room: preservation.Room}
}

func TestSelectedPackageIsLookedAtAgain(t *testing.T) {
	swap := func(path string) error {
		return errors.Join(os.Rename(path, path+".prior"), os.Mkdir(path, 0700))
	}
	for _, tc := range []struct {
		name   string
		change func(*selected) error
		code   delivery.Code
	}{
		{"unchanged", func(*selected) error { return nil }, ""},
		{"archive content", func(p *selected) error { return os.WriteFile(p.ArchivePath, []byte("evil"), 0600) }, delivery.ArchiveChanged},
		{"archive gone", func(p *selected) error { return os.Remove(p.ArchivePath) }, delivery.ArchiveUnsafe},
		{"archive linked", func(p *selected) error { return os.Link(p.ArchivePath, p.ArchivePath+".2") }, delivery.ArchiveUnsafe},
		{"archive writable by others", func(p *selected) error { return os.Chmod(p.ArchivePath, 0666) }, delivery.ArchiveUnsafe},
		{"artifact file gone", func(p *selected) error { return os.Remove(p.ArtifactFile) }, delivery.ResourcesInvalid},
		{"application replaced", func(p *selected) error { return swap(p.AppPath) }, delivery.ResourcesInvalid},
		{"recovery parent replaced", func(p *selected) error { return swap(p.RecoveryParent) }, delivery.ResourcesInvalid},
		{"recovery parent opened to others", func(p *selected) error { return os.Chmod(p.RecoveryParent, 0750) }, delivery.RecoveryParentUnsafe},
		{"another installation", func(p *selected) error { return os.Mkdir(p.shared, 0700) }, delivery.SlotAmbiguous},
		{"installation moved", func(p *selected) error { return os.Rename(p.slot, p.shared) }, delivery.SourceChanged},
		{"folder above the recovery parent opened to others", func(p *selected) error { return os.Chmod(p.Home, 0775) }, delivery.RecoveryParentUnsafe},
		{"no room for the backup", func(p *selected) error {
			p.room = func(_ context.Context, application, profile string, parent *os.File) error {
				if application != p.slot || profile != p.support || parent != p.retired {
					return errors.New("another pair")
				}
				return unix.ENOSPC
			}
			return nil
		}, delivery.NoRoom},
		{"archive in the application", func(p *selected) error {
			p.ArchivePath = p.AppPath + "/inside.zip"
			return os.WriteFile(p.ArchivePath, []byte("test"), 0600)
		}, delivery.ResourceOverlap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := selectedFixture(t)
			requireBindingSetup(t, p.open())
			defer p.close(false)
			requireBindingSetup(t, p.again(t.Context()))
			requireBindingSetup(t, tc.change(p))
			if err := p.again(t.Context()); codeOf(err) != tc.code || (err == nil) != (tc.code == "") {
				t.Fatal(err, codeOf(err))
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if p.again(ctx) == nil {
				t.Fatal("cancelled check accepted")
			}
		})
	}
}

func TestSelectedRecoveryParentMustBePrivate(t *testing.T) {
	for name, change := range map[string]func(string) error{
		"missing":                            os.Remove,
		"folder above it writable by others": func(path string) error { return os.Chmod(filepath.Dir(path), 0775) },
		"shared":                             func(path string) error { return os.Chmod(path, 0755) },
		"link":                               func(path string) error { return errors.Join(os.Rename(path, path+".2"), os.Symlink(path+".2", path)) },
	} {
		t.Run(name, func(t *testing.T) {
			p := selectedFixture(t)
			requireBindingSetup(t, change(p.RecoveryParent))
			if err := p.open(); codeOf(err) != delivery.RecoveryParentUnsafe || p.private != nil {
				t.Fatal(err, p.private)
			}
			_ = p.close(false)
		})
	}
}

// The private directory goes unless the outcome is unknown, also when the disk
// was full in the middle of the copy, and never one that took its place.
func TestSelectedPrivateCopyEndsWithTheOutcome(t *testing.T) {
	for _, mode := range []string{"known", "unknown", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			p := selectedFixture(t)
			requireBindingSetup(t, p.open())
			private := p.private.Name()
			st, err := os.Stat(private)
			if err != nil || st.Mode().Perm() != 0700 || filepath.Dir(private) != os.TempDir() {
				t.Fatal(private, st, err)
			}
			requireBindingSetup(t, os.WriteFile(private+"/half", []byte("copied"), 0600))
			if mode == "replaced" {
				requireBindingSetup(t, errors.Join(os.Rename(private, private+".prior"), os.Mkdir(private, 0700)))
			}
			requireBindingSetup(t, p.close(mode == "unknown"))
			if _, err := os.Stat(private); (err == nil) != (mode != "known") {
				t.Fatal(mode, err)
			}
		})
	}
	for _, full := range []error{unix.ENOSPC, unix.EDQUOT} {
		if err := roomless(delivery.ResourcesInvalid, fmt.Errorf("copy: %w", full)); codeOf(err) != delivery.NoRoom {
			t.Fatal(err)
		}
	}
	if err := roomless(delivery.ResourcesInvalid, unix.EIO); codeOf(err) != delivery.ResourcesInvalid {
		t.Fatal(err)
	}
}

// Whatever the last owner did is unknown after a panic, also when the command had
// not said so yet.
func TestSelectedPrivateCopyOutlivesAPanic(t *testing.T) {
	for _, mode := range []string{"panic", "panic after the first effect", "unknown", "refused", "verified"} {
		t.Run(mode, func(t *testing.T) {
			p := selectedFixture(t)
			requireBindingSetup(t, p.open())
			session := updater.RequestClosedUpdate()
			if mode == "panic after the first effect" || mode == "unknown" {
				session.Unaccount()
			}
			private, returned := p.private.Name(), false
			func() {
				defer func() { _ = recover() }()
				_ = p.lend(session, func() error {
					switch mode {
					case "unknown", "refused":
						return errors.New(mode)
					case "verified":
						return nil
					}
					panic(mode)
				})
				returned = true
			}()
			_, err := os.Stat(private)
			if known := mode == "refused" || mode == "verified"; returned != (known || mode == "unknown") || errors.Is(err, os.ErrNotExist) != known {
				t.Fatal(returned, err)
			}
			if _, err := p.private.Stat(); err == nil {
				t.Fatal("still open")
			}
		})
	}
}

func TestLocalPackageFailureConsumesTheInitiator(t *testing.T) {
	i := &Initiator{state: &initiatorState{}}
	copy := *i
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for range 2 {
		if err := copy.WithPackage(ctx, updater.RequestClosedUpdate(), LocalPackage{}, func(context.Context, string, download.Archive) error { t.Fatal("unexpected read"); return nil },
			func(context.Context, client.ClosedSite) (time.Time, error) {
				t.Fatal("unexpected site")
				return time.Time{}, nil
			},
			func(context.Context, *verification.Target, *Backup) error { t.Fatal("unexpected effect"); return nil }); err == nil || !i.state.spent.Load() {
			t.Fatal("invalid entry reusable")
		}
	}
}

func TestFailedCaptureNamesAFullDisk(t *testing.T) {
	for _, tc := range []struct {
		cause error
		code  delivery.Code
	}{{nil, ""}, {unix.EIO, ""}, {errors.Join(errors.New("copy"), unix.ENOSPC), delivery.NoRoom}, {unix.EDQUOT, delivery.NoRoom}} {
		if err := unsaved(tc.cause); err == nil || codeOf(err) != tc.code || tc.cause != nil && !errors.Is(err, tc.cause) {
			t.Fatal(tc.cause, err)
		}
	}
}
