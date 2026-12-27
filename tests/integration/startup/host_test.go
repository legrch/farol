//go:build darwin || linux

package startup_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	command "github.com/legrch/farol/apps/engine/modules/release/command/updater"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	domain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// A Node 24 host passes the two original descriptors through its real
// serializer. Only package attestation and the actual installation are
// doubles. The child never runs code from the synthetic package.
func TestClosedHostTransport(t *testing.T) {
	if len(os.Args) >= 4 && os.Args[2] == "--" && os.Args[3] == "closed-host-child" {
		const buildID = "46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393"
		entry := command.NewInstallation(command.InstallationDependencies{
			BuildID: buildID, Decode: input.DecodeClosedUpdate,
			Apply: func(ctx context.Context, b profile.Binding, i domain.Installation, files command.InstallationFiles) (*service.ApplyResult, error) {
				if b.ProfileID != "fixture" || i.Source != transportSource || files.Private.Name() != filepath.Join(b.Root, "private") || files.Recovery.Name() != filepath.Join(b.Root, "recovery") {
					return nil, os.ErrInvalid
				}
				for _, f := range []*os.File{files.Application, files.Metadata, files.Private, files.Recovery} {
					flags, err := unix.FcntlInt(f.Fd(), unix.F_GETFD, 0)
					if err != nil || flags&unix.FD_CLOEXEC == 0 {
						return nil, os.ErrInvalid
					}
				}
				for _, f := range []*os.File{files.Private, files.Recovery} {
					held, err := f.Stat()
					named, statErr := os.Lstat(f.Name())
					if err != nil || statErr != nil || !os.SameFile(held, named) {
						return nil, os.ErrInvalid
					}
				}
				borrow := native.NewPackageLoan(native.PackageFiles{Application: files.Application, Metadata: files.Metadata, Private: files.Private, Recovery: files.Recovery, RecoveryID: i.RecoveryID, Selection: i.Selection}).Bind(buildID)
				err := borrow(ctx, i.Manifest, func(pkg native.LocalPackage) error {
					if !domain.ID(pkg.RecoveryID) || pkg.RecoveryID != i.RecoveryID || pkg.Application.Name() != filepath.Join(b.Root, "test package", "Farol.app") || pkg.Artifact != filepath.Join(b.Root, "test package", "artifact.json") || pkg.Approved.Artifact != i.Target.Digest {
						return os.ErrInvalid
					}
					return nil
				})
				if err != nil {
					return nil, err
				}
				return &service.ApplyResult{Operation: release.Operation{ID: strings.Repeat("3", 32), Source: i.Source, Target: i.Target}, Helper: release.HelperSelfIdentity{PID: 45, ProcessStart: "fixture"}}, nil
			},
		})
		os.Exit(entry.Run(os.Args[4:], os.Stdin, os.Stdout, os.Stderr))
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("Node 24 required for the release host test")
	}
	cmd := exec.CommandContext(ctx, node, "--experimental-test-module-mocks", "testdata/closed.mjs", binary, root)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("host: %v: %s", err, out)
	}
}
