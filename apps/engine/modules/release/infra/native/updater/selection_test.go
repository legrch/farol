//go:build darwin || linux

package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

// Disposable names and descriptors only. The callback stands in for the
// invocation; no profile, packaged application or install is used.
func TestPackageLoan(t *testing.T) {
	for _, fault := range []string{"valid", "directory before", "metadata before", "different bytes", "metadata read-write", "missing app", "missing metadata", "same bytes after", "directory after", "in-place after", "cancel", "lost response", "borrow closed", "duplicate closed", "incorrect build", "aliased reply", "concurrent"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			root, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			app, file := filepath.Join(root, "Farol.app"), filepath.Join(root, "artifact.json")
			must(os.Mkdir(app, 0755))
			bytes := []byte("{ \"label\": \"test\" }\n")
			must(os.WriteFile(file, bytes, 0600))
			open := func(path string) *os.File {
				f, err := os.Open(path)
				must(err)
				t.Cleanup(func() { _ = f.Close() })
				return f
			}
			application, metadata := open(app), open(file)
			describe := func(f *os.File) map[string]string {
				st, err := descriptor.Stat(int(f.Fd()))
				must(err)
				return map[string]string{"device": fmt.Sprint(st.Dev), "inode": fmt.Sprint(st.Ino)}
			}
			m := selection.Manifest{Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta, Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15", SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64), BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64), ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123, Platform: "darwin", Arch: "arm64", Signing: "unsigned"}
			manifest, err := json.Marshal(m)
			must(err)
			digest := sha256.Sum256(bytes)
			record, err := json.Marshal(map[string]any{
				"schema": "farol.closed-package/1", "appPath": app, "artifactFile": file,
				"appIdentity": describe(application), "artifactIdentity": describe(metadata),
				"metadataSha256": hex.EncodeToString(digest[:]),
				"expected":       map[string]string{"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256},
			})
			must(err)
			l := PackageFiles{Application: application, Metadata: metadata, Selection: string(record)}
			build := m.BuildID
			swapDir := func() { must(os.Rename(app, app+".previous")); must(os.Mkdir(app, 0755)) }
			swapFile := func() { must(os.Rename(file, file+".previous")); must(os.WriteFile(file, bytes, 0600)) }
			wantCalls := 0
			switch fault {
			case "directory before":
				swapDir()
			case "metadata before":
				swapFile()
			case "different bytes":
				must(os.WriteFile(file, []byte("different"), 0600))
			case "metadata read-write":
				f, err := os.OpenFile(file, os.O_RDWR, 0)
				must(err)
				defer f.Close()
				l.Metadata = f
			case "missing app":
				l.Application = nil
			case "missing metadata":
				l.Metadata = nil
			case "incorrect build":
				build = strings.Repeat("f", 64)
			default:
				wantCalls = 1
			}
			loan := NewPackageLoan(l)
			alias := loan
			borrow := loan.Bind(build)
			again := alias.Bind(build)
			l.Selection = "changed"
			calls := 0
			var retained *os.File
			callback := func(p LocalPackage) error {
				calls++
				retained = p.Application
				if p.Application == application || p.Application.Name() != app || p.Artifact != file || p.MetadataSHA256 != hex.EncodeToString(digest[:]) || p.Approved.BuildID != build || p.Approved.Artifact != m.ArtifactSha256 {
					t.Fatal("crossed selection")
				}
				flags, err := unix.FcntlInt(retained.Fd(), unix.F_GETFD, 0)
				if err != nil || flags&unix.FD_CLOEXEC == 0 {
					t.Fatal("inheritable copy")
				}
				switch fault {
				case "same bytes after":
					swapFile()
				case "directory after":
					swapDir()
				case "in-place after":
					must(os.WriteFile(file, []byte("changed"), 0600))
				case "cancel":
					cancel()
				case "lost response":
					return os.ErrDeadlineExceeded
				case "borrow closed":
					must(metadata.Close())
				case "duplicate closed":
					must(retained.Close())
				case "concurrent":
					denied := make(chan error, 1)
					go func() { denied <- alias.Bind(build)(ctx, manifest, func(LocalPackage) error { return nil }) }()
					if err := <-denied; err == nil {
						t.Fatal("concurrent rebinding reopened loan")
					}
				case "aliased reply":
					if err := again(ctx, manifest, func(LocalPackage) error { t.Fatal("accepted second call"); return nil }); err == nil {
						t.Fatal("reentered")
					}
				}
				return nil
			}
			err = borrow(ctx, manifest, callback)
			success := fault == "valid" || fault == "aliased reply" || fault == "concurrent"
			if (err == nil) != success || calls != wantCalls {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			if calls == 1 && !success {
				if uncertain, ok := updater.Verdict(err); !ok || !uncertain {
					t.Fatalf("expected unknown on late loss: %v", err)
				}
			}
			if err := again(t.Context(), manifest, callback); err == nil || calls != wantCalls {
				t.Fatal("replayed loan")
			}
			if err := loan.Bind(build)(t.Context(), manifest, callback); err == nil || calls != wantCalls {
				t.Fatal("late rebinding reopened loan")
			}
			if retained != nil {
				if _, err := retained.Stat(); err == nil {
					t.Fatal("duplicate escaped")
				}
			}
			if _, err := application.Stat(); err != nil {
				t.Fatal("closed application")
			}
			if fault != "borrow closed" {
				if _, err := metadata.Stat(); err != nil {
					t.Fatal("closed metadata")
				}
				if off, err := metadata.Seek(0, 1); err != nil || off != 0 {
					t.Fatal("moved metadata offset")
				}
			}
		})
	}
}

func TestPackageLoanNeedsOwner(t *testing.T) {
	var loan PackageLoan
	if err := loan.Bind("build")(t.Context(), nil, func(LocalPackage) error { t.Fatal("unowned invocation"); return nil }); err == nil {
		t.Fatal("zero loan accepted")
	}
}

// The command labels fd6 and fd7 with their respective names in the frame.
// Neither a matching name nor two valid, separate directories prove the order
// of the descriptors received from the launcher.
func TestInstallationDirectoryLoans(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"profile", "slot", "application", "scratch", "backup"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	archive, metadata := filepath.Join(root, "package.zip"), filepath.Join(root, "artifact.json")
	for _, path := range []string{archive, metadata} {
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lend := func(actual, label string) *os.File {
		t.Helper()
		fd, err := unix.Open(filepath.Join(root, actual), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		f := os.NewFile(uintptr(fd), filepath.Join(root, label))
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	app := lend("application", "application")
	check := func(scratch, backup string) error {
		return checkLocalPaths(t.Context(), filepath.Join(root, "profile"), filepath.Join(root, "slot"),
			archive, metadata, app, lend(scratch, "scratch"), lend(backup, "backup"))
	}
	if err := check("scratch", "backup"); err != nil {
		t.Fatal(err)
	}
	if check("backup", "scratch") == nil || check("scratch", "scratch") == nil || check("backup", "backup") == nil {
		t.Fatal("accepted crossed or repeated directory loans")
	}
}
