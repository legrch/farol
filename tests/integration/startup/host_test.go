//go:build darwin || linux

package startup_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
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
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// Node 24 uses the real serializer and inherited descriptors. Attestation,
// desktop closure and installation are synthetic. No installed state is used.
func TestClosedHostTransport(t *testing.T) {
	if len(os.Args) >= 4 && os.Args[2] == "--" && os.Args[3] == "closed-host-child" {
		scenario := os.Getenv("FIXTURE_REPLY")
		source := transportSource
		// farol.tree-digest/v2 for the disposable Contents/run fixture.
		source.Digest = "76e6d78e06754c6b43fc8a68ebdb17b9a953713528122e0cd67cb150c4e5da13"
		const buildID = "46e9de5303a0a5121f6c69a335f48a6c61d638595ed95ac585066eea29f67393"
		entry := command.NewInstallation(command.BindInstallation(command.InstallationPorts{
			BuildID: buildID, Decode: input.DecodeClosedUpdate,
			Apply: func(ctx context.Context, b profile.Binding, i domain.Installation, files command.InstallationFiles) (*service.ApplyResult, error) {
				if b.ProfileID != "fixture" || i.Source != source || files.Private.Name() != filepath.Join(b.Root, "private") || files.Recovery.Name() != filepath.Join(b.Root, "recovery") {
					return nil, os.ErrInvalid
				}
				var marker unix.Stat_t
				name := filepath.Join(b.Root, "profile.json")
				raw, err := os.ReadFile(name)
				if err != nil || unix.Lstat(name, &marker) != nil || i.ProfileMarkerSHA256 != fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "farol.profile-marker/1\n%d\n%d\n%s", marker.Dev, marker.Ino, raw))) {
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
				var digest string
				err = borrow(ctx, i.Manifest, func(pkg native.LocalPackage) error {
					if !domain.ID(pkg.RecoveryID) || pkg.RecoveryID != i.RecoveryID || pkg.Application.Name() != filepath.Join(b.Root, "test package", "Farol.app") || pkg.Artifact != filepath.Join(b.Root, "test package", "artifact.json") || pkg.Approved.Artifact != i.Target.Digest {
						return os.ErrInvalid
					}
					digest = captureHostPair(t, ctx, b.Root, pkg, i.Source, scenario)
					return nil
				})
				if err != nil {
					return nil, err
				}
				if scenario == "lost" || scenario == "partial" || scenario == "after-app" || scenario == "writing" {
					// No reply may promote an incomplete or unobserved capture.
					return nil, os.ErrDeadlineExceeded
				}
				return &service.ApplyResult{RecoveryID: i.RecoveryID, ProfileDigest: digest, Operation: release.Operation{ID: strings.Repeat("3", 32), Source: i.Source, Target: i.Target}, Helper: release.HelperSelfIdentity{PID: 45, ProcessStart: "fixture"}}, nil
			},
		}))
		code := entry.Run(os.Args[4:], os.Stdin, os.Stdout, os.Stderr)
		if scenario == "writing" && code == 79 {
			// Only the interrupted fixture inherits this test-owned channel.
			_, _ = unix.Write(10, []byte{1})
		}
		os.Exit(code)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{
		"success", "lost", "launch", "launch-lost", "launch-partial", "launch-after-app", "launch-wrong-contract",
		"launch-recorded", "launch-recorded-lost", "launch-recorded-partial", "launch-recorded-interrupted", "launch-recorded-writing",
		"launch-recorded-occupied", "launch-recorded-stale", "launch-recorded-before", "launch-recorded-after",
	} {
		t.Run(scenario, func(t *testing.T) { runClosedHost(t, binary, scenario) })
	}
}

func runClosedHost(t *testing.T, binary, scenario string) {
	t.Helper()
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
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root, "FIXTURE_REPLY=" + scenario}
	writing := scenario == "launch-recorded-writing"
	var release, ended *os.File
	if writing {
		// Pass two test-only pipes through the supervisor to the original
		// child. The fixture can now observe capture after supervisor loss
		// without polling a pathname, sending a signal or starting a retry.
		permit, sender, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer permit.Close()
		defer sender.Close()
		receiver, finish, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer finish.Close()
		defer receiver.Close()
		cmd.ExtraFiles = []*os.File{permit, finish}
		release, ended = sender, receiver
		until, _ := ctx.Deadline()
		if err := ended.SetReadDeadline(until); err != nil {
			t.Fatal(err)
		}
	}
	out, err := cmd.CombinedOutput()
	if writing {
		for _, f := range cmd.ExtraFiles {
			_ = f.Close()
		}
	}
	if scenario == "launch-recorded-interrupted" || writing {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 79 {
			t.Fatalf("expected interruption before the supervisor could publish: %v: %s", err, out)
		}
		// A fresh process has only the pre-dispatch evidence. No active
		// profile, target selection or child binding is passed to the reader.
		read := func(mode string) ([]byte, error) {
			reader := exec.CommandContext(ctx, node, "testdata/closed.mjs", "-", root)
			reader.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TMPDIR=" + root, "FIXTURE_REPLY=" + mode}
			return reader.CombinedOutput()
		}
		if writing {
			first, inspectErr := read("reopen-writing")
			_, resumeErr := release.Write([]byte{1})
			_ = release.Close()
			// A terminal byte and EOF witness both completion and child exit.
			last, waitErr := io.ReadAll(io.LimitReader(ended, 2))
			if inspectErr != nil || resumeErr != nil || waitErr != nil || len(last) != 1 || last[0] != 1 {
				t.Fatalf("interrupted capture: read %v: %s, resume %v, wait %v: %x", inspectErr, first, resumeErr, waitErr, last)
			}
		}
		out, err = read("reopen")
	}
	if err != nil {
		t.Fatalf("host: %v: %s", err, out)
	}
}

func captureHostPair(t *testing.T, ctx context.Context, root string, pkg native.LocalPackage, source release.Build, scenario string) string {
	t.Helper()
	app := filepath.Join(root, "Applications", "Farol.app")
	user := filepath.Join(root, "io.github.legrch.farol")
	state := filepath.Join(user, "farol-state")
	marker := filepath.Join(state, "secure-mcp-connector", "computer-authority", "execution-fence-mutation.lock")
	if err := os.MkdirAll(filepath.Join(app, "Contents"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(marker, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "Contents", "run"), []byte("run"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "config.json"), []byte(`{"enabled":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	// This child exits via os.Exit, so close the fixture before returning to Apply.
	var opened []*os.File
	defer func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}()
	open := func(name string) *os.File {
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		opened = append(opened, f)
		return f
	}
	var st unix.Stat_t
	if err := unix.Stat(state, &st); err != nil {
		t.Fatal(err)
	}
	proof := domain.Closure{
		Desktop: release.HelperSelfIdentity{PID: int64(os.Getppid()), ProcessStart: "fixture"},
		Receipt: release.HelperPredecessor{
			Kind: "confirmed_closed", StartedAt: "2026-12-27T03:00:00.000Z", LastQuitSHA256: strings.Repeat("c", 64),
			StateIdentity: release.HelperIdentity{Device: fmt.Sprint(uint64(st.Dev)), Inode: fmt.Sprint(st.Ino)},
		},
		MarkerAbsent: true, Drained: true, ProcessGone: true,
	}
	want := filepath.Join(pkg.Recovery.Name(), "farol-closed-pair-"+pkg.RecoveryID)
	stopAt := ""
	switch scenario {
	case "partial":
		stopAt = want
	case "after-app":
		stopAt = filepath.Join(want, "Farol.app", "Contents", "run")
	}
	paused := false
	pair, err := preservation.CaptureFor(ctx, preservation.Request{
		Applications: open(filepath.Dir(app)), Application: open(app), Profile: open(user),
		Parent: pkg.Recovery, Mutation: open(marker), Source: source, Proof: proof,
		Observe: func(context.Context) (domain.Closure, error) {
			if scenario == "writing" && !paused {
				if _, err := os.Lstat(want); err == nil {
					paused = true
					if n, err := unix.Write(8, []byte{1}); n != 1 || err != nil {
						t.Fatalf("signal wrapper: %d %v", n, err)
					}
					var permission [1]byte
					if n, err := unix.Read(9, permission[:]); n != 1 || err != nil || permission[0] != 1 {
						t.Fatalf("resume capture: %d %v", n, err)
					}
				} else if !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			if stopAt != "" {
				if _, err := os.Lstat(stopAt); err == nil {
					return domain.Closure{}, os.ErrDeadlineExceeded
				} else if !os.IsNotExist(err) {
					t.Fatal(err)
				}
			}
			return proof, nil
		},
	}, pkg.RecoveryID)
	if stopAt != "" {
		var partial *preservation.Partial
		if pair != nil || !errors.As(err, &partial) || partial.Root != want || !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("partial pair: %v", err)
		}
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := pair.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pair.VerifySaved(ctx); err != nil || pair.Root() != want {
		t.Fatalf("saved pair: %v", err)
	}
	return pair.ProfileDigest()
}
