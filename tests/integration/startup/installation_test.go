//go:build darwin || linux

package startup_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/boot/container"
	deliverysvc "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	updatercommand "github.com/legrch/farol/apps/engine/modules/release/command/updater"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	inputnative "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/updater"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
)

const transportID = "0123456789abcdef0123456789abcdef"

const (
	occupiedLocal   = "occupied lifetime"
	occupiedPackage = "occupied package lifetime"
	occupiedCrossed = "occupied crossed metadata"
)

var transportSource = release.Build{Version: "0.1.0-owner.beta.1", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)}

// Exercise the command and real borrowed descriptors in a fresh process.
// Apply is synthetic except for real refusals at an unrelated root and a
// held profile lock. No installed profile or helper runs.
func TestInstallationTransport(t *testing.T) {
	if len(os.Args) >= 4 && os.Args[2] == "--" && os.Args[3] == "installation-child" {
		runInstallationChild(os.Args[4:])
	}
	t.Run(occupiedLocal, func(t *testing.T) { installationAtClaim(t, occupiedLocal) })
	if runtime.GOOS == "darwin" {
		for _, name := range []string{occupiedPackage, occupiedCrossed} {
			t.Run(name, func(t *testing.T) { installationAtClaim(t, name) })
		}
	}
	for _, tc := range []struct {
		name   string
		exit   int
		events string
	}{
		{"normal", 0, "apply\nborrow\n"},
		{"bad flags", 2, ""},
		{"wrong application kind", 70, ""},
		{"invalid request", 70, ""},
		{"crossed metadata", 79, "apply\n"},
		{"lost response", 79, "apply\nborrow\n"},
		{"closed stdout", 79, "apply\nborrow\n"},
		{"regular stdout", 70, ""},
		{"unrelated site", 79, ""},
		{"read-only stdout", 70, ""},
		{"different result", 79, "apply\nborrow\n"},
		{"different recovery", 79, "apply\nborrow\n"},
		{"missing recovery", 79, "apply\nborrow\n"},
		{"missing digest", 79, "apply\nborrow\n"},
		{"short digest", 79, "apply\nborrow\n"},
		{"long digest", 79, "apply\nborrow\n"},
		{"uppercase digest", 79, "apply\nborrow\n"},
		{"nonhex digest", 79, "apply\nborrow\n"},
		{"closed loan", 79, "apply\nborrow\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			open := func(name string) *os.File {
				f, err := os.Open(filepath.Join(root, name))
				must(err)
				t.Cleanup(func() { _ = f.Close() })
				return f
			}
			for _, name := range []string{"Farol.app", "private", "recovery"} {
				must(os.Mkdir(filepath.Join(root, name), 0700))
			}
			metadata := []byte("{\"fixture\":true}\n")
			must(os.WriteFile(filepath.Join(root, "artifact.json"), metadata, 0600))
			app, artifact := open("Farol.app"), open("artifact.json")
			m := transportManifest()
			wire := installationFrame(t, root, strings.Repeat("5", 64), m, app, artifact, metadata)
			if tc.name == "crossed metadata" {
				must(os.WriteFile(filepath.Join(root, "other.json"), metadata, 0600))
				artifact = open("other.json")
			}
			if tc.name == "invalid request" {
				wire["unexpected"] = "private-marker"
			}
			frame, err := json.Marshal(wire)
			must(err)
			reader, writer, err := os.Pipe()
			must(err)
			defer reader.Close()
			defer writer.Close()
			id := transportFileID(t, open("."))
			flags := []string{"--profile", "fixture", "--profile-root", root, "--profile-device", id["device"], "--profile-inode", id["inode"], "--expected-build", m.BuildID}
			if tc.name == "bad flags" {
				flags = append(flags, "--profile", "other")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			exe, err := os.Executable()
			must(err)
			cmd := exec.CommandContext(ctx, exe, append([]string{"-test.run=^TestInstallationTransport$", "--", "installation-child"}, flags...)...)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "FAROL_INSTALLATION_CASE="+tc.name)
			cmd.ExtraFiles = []*os.File{reader, app, artifact, open("private"), open("recovery")}
			if tc.name == "wrong application kind" {
				cmd.ExtraFiles[1] = artifact
			}
			var out, diagnostics bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &diagnostics
			if tc.name == "regular stdout" {
				sink, err := os.Create(filepath.Join(root, "sink"))
				must(err)
				defer sink.Close()
				cmd.Stdout = sink
			}
			if tc.name == "read-only stdout" {
				sink, other, err := os.Pipe()
				must(err)
				defer sink.Close()
				defer other.Close()
				cmd.Stdout = sink
			}
			if tc.name == "closed stdout" {
				gone, output, err := os.Pipe()
				must(err)
				defer output.Close()
				must(gone.Close())
				cmd.Stdout = output
			}
			must(cmd.Start())
			_ = reader.Close()
			_, writeErr := writer.Write(frame)
			_ = writer.Close()
			err = cmd.Wait()
			if ctx.Err() != nil || cmd.ProcessState.ExitCode() != tc.exit || (writeErr != nil && tc.name != "bad flags" && tc.name != "wrong application kind") {
				t.Fatalf("exit=%v write=%v stderr=%s stdout=%s", err, writeErr, diagnostics.String(), out.String())
			}
			if tc.name == "regular stdout" {
				info, err := os.Stat(filepath.Join(root, "sink"))
				must(err)
				if info.Size() != 0 {
					t.Fatal("wrote result to a file")
				}
			}
			events, err := os.ReadFile(filepath.Join(root, "entries"))
			if err != nil && !errors.Is(err, os.ErrNotExist) || string(events) != tc.events {
				t.Fatalf("entries=%q err=%v", events, err)
			}
			if tc.exit != 0 {
				if out.Len() != 0 || strings.Contains(diagnostics.String(), root) || strings.Contains(diagnostics.String(), "private-marker") {
					t.Fatalf("non-opaque refusal: %q %q", out.String(), diagnostics.String())
				}
				return
			}
			want, err := json.Marshal(map[string]string{
				"schema": "farol.closed-update-result/1", "status": "verified_closed",
				"operationId": transportID, "buildId": m.BuildID, "artifactSha256": m.ArtifactSha256,
				"recoveryId": strings.Repeat("4", 32), "profileDigest": strings.Repeat("d", 64),
			})
			must(err)
			if diagnostics.Len() != 0 || out.Len() > 512 || !bytes.Equal(out.Bytes(), append(want, '\n')) {
				t.Fatalf("unexpected result: %q %q", out.String(), diagnostics.String())
			}
		})
	}
}

func runInstallationChild(args []string) {
	buildID := strings.Repeat("b", 64)
	record := func(event string) {
		f, err := os.OpenFile("entries", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(20)
		}
		if _, err := f.WriteString(event + "\n"); err != nil || f.Close() != nil {
			os.Exit(21)
		}
	}
	command := updatercommand.NewInstallation(updatercommand.BindInstallation(updatercommand.InstallationPorts{
		BuildID: buildID, Decode: inputnative.DecodeClosedUpdate,
		Apply: func(ctx context.Context, binding profile.Binding, in updaterdomain.Installation, files updatercommand.InstallationFiles) (*deliverysvc.ApplyResult, error) {
			record("apply")
			want, ok := profile.ParseBinding(args, buildID)
			target := release.Build{Version: "0.2.0-owner.beta.1", BuildID: buildID, Digest: strings.Repeat("e", 64)}
			if !ok || binding != want || in.Source != transportSource || in.Target != target ||
				in.ArchivePath != filepath.Join(binding.Root, "Farol-0.2.0-owner.beta.1-darwin-arm64.zip") ||
				in.ProfileMarkerSHA256 != strings.Repeat("5", 64) || in.RecoveryID != strings.Repeat("4", 32) || in.PrivateDirectory != filepath.Join(binding.Root, "private") || in.RecoveryParent != filepath.Join(binding.Root, "recovery") {
				os.Exit(22)
			}
			loan := native.NewPackageLoan(native.PackageFiles{Application: files.Application, Metadata: files.Metadata, Private: files.Private, Recovery: files.Recovery, RecoveryID: in.RecoveryID, Selection: in.Selection})
			err := loan.Bind(buildID)(ctx, in.Manifest, func(p native.LocalPackage) error {
				record("borrow")
				if p.RecoveryID != in.RecoveryID {
					os.Exit(25)
				}
				for f, path := range map[*os.File]string{p.Private: in.PrivateDirectory, p.Recovery: in.RecoveryParent} {
					actual, err := f.Stat()
					expected, statErr := os.Stat(path)
					if err != nil || statErr != nil || !os.SameFile(actual, expected) {
						os.Exit(23)
					}
				}
				if os.Getenv("FAROL_INSTALLATION_CASE") == "lost response" {
					return os.ErrDeadlineExceeded
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
			op := release.Operation{ID: transportID, Source: in.Source, Target: in.Target}
			result := &deliverysvc.ApplyResult{
				Operation: op, Helper: release.HelperSelfIdentity{PID: 42, ProcessStart: "fixture"},
				RecoveryID: in.RecoveryID, ProfileDigest: strings.Repeat("d", 64),
			}
			switch os.Getenv("FAROL_INSTALLATION_CASE") {
			case "different result":
				result.Operation.Target.Digest = op.Source.Digest
			case "different recovery":
				result.RecoveryID = strings.Repeat("6", 32)
			case "missing recovery":
				result.RecoveryID = ""
			case "missing digest":
				result.ProfileDigest = ""
			case "short digest":
				result.ProfileDigest = strings.Repeat("d", 63)
			case "long digest":
				result.ProfileDigest = strings.Repeat("d", 65)
			case "uppercase digest":
				result.ProfileDigest = strings.Repeat("D", 64)
			case "nonhex digest":
				result.ProfileDigest = strings.Repeat("g", 64)
			case "closed loan":
				if files.Recovery.Close() != nil {
					os.Exit(26)
				}
			}
			return result, nil
		},
	}))
	if os.Getenv("FAROL_INSTALLATION_CASE") == "unrelated site" {
		command = updatercommand.NewInstallation(container.ReleaseClosedInstallation(buildID))
	}
	switch scenario := os.Getenv("FAROL_INSTALLATION_CASE"); scenario {
	case occupiedLocal, occupiedPackage, occupiedCrossed:
		deps := updatercommand.VacantInstallation(buildID, inputnative.DecodeClosedUpdate, func(_ context.Context, b profile.Binding, in updaterdomain.Installation, files updatercommand.InstallationFiles) (deliverysvc.Installation, error) {
			record("bind")
			return deliverysvc.Installation{WithOwner: func(ctx context.Context, source release.Build, archive string, manifest []byte, _ func(context.Context, deliverysvc.LocalUpdate) error) error {
				record("claim")
				home, err := os.Getwd()
				if err != nil {
					os.Exit(27)
				}
				if scenario == occupiedLocal {
					err = container.ReleaseInitiator(in.ProfileMarkerSHA256).Local(ctx, home, "legacy", b, func(context.Context, *native.LocalOwners) error {
						os.Exit(28)
						return nil
					})
				} else {
					loan := native.NewPackageLoan(native.PackageFiles{
						Home: home, Location: "legacy", Binding: b, Selection: in.Selection, RecoveryID: in.RecoveryID,
						Application: files.Application, Metadata: files.Metadata, Private: files.Private, Recovery: files.Recovery,
					})
					service := container.ReleaseInstallation(buildID, in, loan)
					err = service.WithOwner(ctx, source, archive, manifest, func(context.Context, deliverysvc.LocalUpdate) error {
						os.Exit(28)
						return nil
					})
				}
				if scenario == occupiedCrossed {
					var refusal *updaterdomain.Failure
					if !errors.As(err, &refusal) || refusal.Uncertain() || errors.Is(err, unix.EWOULDBLOCK) || ctx.Err() != nil {
						os.Exit(33)
					}
					record("refused")
					return err
				}
				if !errors.Is(err, unix.EWOULDBLOCK) || ctx.Err() != nil {
					fmt.Fprintln(os.Stderr, err)
					os.Exit(29)
				}
				record("busy")
				return err
			}}, nil
		})
		code := updatercommand.NewInstallation(deps).Run(args, os.Stdin, os.Stdout, os.Stderr)
		// The parent unlocks after refusal, then signals EOF. Another
		// wrapper must remain spent even with the lifetime now available.
		var ack [1]byte
		if n, err := unix.Write(8, []byte{1}); n != 1 || err != nil {
			os.Exit(30)
		}
		if n, err := unix.Read(0, ack[:]); n != 0 || err != nil {
			os.Exit(31)
		}
		if updatercommand.NewInstallation(deps).Run(args, os.Stdin, os.Stdout, os.Stderr) != 79 {
			os.Exit(32)
		}
		os.Exit(code)
	}
	code := command.Run(args, os.Stdin, os.Stdout, os.Stderr)
	if os.Getenv("FAROL_INSTALLATION_CASE") == "wrong application kind" {
		for fd := 3; fd <= 7; fd++ {
			if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); !errors.Is(err, unix.EBADF) {
				os.Exit(24)
			}
		}
	}
	os.Exit(code)
}

func transportManifest() selection.Manifest {
	return selection.Manifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta,
		Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15",
		SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64),
		BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64),
		ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123, Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
}

func transportFileID(t *testing.T, f *os.File) map[string]string {
	t.Helper()
	st, err := descriptor.Stat(int(f.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"device": fmt.Sprint(st.Dev), "inode": fmt.Sprint(st.Ino)}
}

func installationFrame(t *testing.T, root, marker string, m selection.Manifest, app, artifact *os.File, metadata []byte) map[string]any {
	return map[string]any{
		"profileMarkerSha256": marker,
		"schema":              "farol.closed-update/1", "recoveryId": strings.Repeat("4", 32), "archivePath": filepath.Join(root, m.ArchiveName),
		"manifest": m, "privateDirectory": filepath.Join(root, "private"), "recoveryParent": filepath.Join(root, "recovery"),
		"expectedSource": map[string]string{"version": transportSource.Version, "buildId": transportSource.BuildID, "digest": transportSource.Digest},
		"selection": map[string]any{
			"schema": "farol.closed-package/1", "appPath": app.Name(), "artifactFile": artifact.Name(),
			"appIdentity": transportFileID(t, app), "artifactIdentity": transportFileID(t, artifact), "metadataSha256": fmt.Sprintf("%x", sha256.Sum256(metadata)),
			"expected": map[string]string{"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256},
		},
	}
}

// The fixture owns the real Computer lock. EWOULDBLOCK distinguishes an
// unchanged marker reaching the nonblocking claim from an earlier refusal.
// No app, profile or archive outside the disposable home is selected.
func TestReleaseInstallationMarkerAtClaim(t *testing.T) {
	installationAtClaim(t, "")
}

// A shared sticky ancestor fails the physical profile walk. On such hosts
// the transport case also tries the same private checkout area as launchFixture.
func installationHome(t *testing.T, transport bool) string {
	t.Helper()
	parents := []string{os.TempDir()}
	if transport {
		parents = append(parents, filepath.Join("..", "..", "..", "_output", "tmp"))
	}
	for i, parent := range parents {
		home, err := tryInstallationHome(t, parent, i != 0)
		if err == nil {
			return home
		}
		if !errors.Is(err, os.ErrPermission) && !errors.Is(err, unix.EROFS) {
			t.Fatal(err)
		}
		t.Logf("cannot use installation fixture under %s: %v", parent, err)
	}
	t.Skip("no writable temporary directory permits the physical profile walk")
	return ""
}

func tryInstallationHome(t *testing.T, parent string, create bool) (string, error) {
	t.Helper()
	if create {
		if err := os.MkdirAll(parent, 0700); err != nil {
			return "", err
		}
	}
	tmp, err := os.MkdirTemp(parent, "startup-installation-")
	if err != nil {
		return "", err
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(tmp); err != nil {
			t.Error(err)
		}
	})
	path, err := filepath.Abs(tmp)
	if err != nil {
		return "", err
	}
	home, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	for dir := home; ; dir = filepath.Dir(dir) {
		var st unix.Stat_t
		if err := unix.Lstat(dir, &st); err != nil {
			return "", err
		}
		if st.Mode&07022 != 0 || st.Uid != 0 && int(st.Uid) != os.Geteuid() {
			return "", &os.PathError{Op: "profile ancestry", Path: dir, Err: os.ErrPermission}
		}
		if dir == "/" {
			return home, nil
		}
	}
}

func installationAtClaim(t *testing.T, scenario string) {
	t.Helper()
	if dir := os.Getenv("RUNNER_TEMP"); filepath.IsAbs(dir) {
		t.Setenv("TMPDIR", dir)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home := installationHome(t, scenario != "")
	state := filepath.Join(home, "Library/Application Support/io.github.legrch.farol/farol-state")
	root := filepath.Join(state, "go-core")
	for _, name := range []string{
		filepath.Join(home, "Applications/Farol.app"), filepath.Join(home, "Farol.app"),
		filepath.Join(home, "private"), filepath.Join(home, "recovery"),
		filepath.Join(filepath.Dir(state), "installed-updates"),
		filepath.Join(root, "computer"), filepath.Join(root, "task"), filepath.Join(root, "chat"),
	} {
		must(os.MkdirAll(name, 0700))
	}
	open := func(path string) *os.File {
		f, err := os.Open(path)
		must(err)
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	lockPath := filepath.Join(root, "computer", "computer-access.lock")
	must(os.WriteFile(lockPath, nil, 0600))
	lock, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	must(err)
	defer lock.Close()
	must(unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB))
	var rs unix.Stat_t
	must(unix.Stat(root, &rs))
	binding := profile.Binding{Root: root, ProfileID: "fixture", Device: uint64(rs.Dev), Inode: rs.Ino}
	marker := filepath.Join(root, "profile.json")
	data := []byte("{\"schema\":\"farol-native-profile/2\",\"profileId\":\"fixture\",\"computerId\":\"original\"}\n")
	must(os.WriteFile(marker, data, 0600))
	pin := open(marker)
	id := transportFileID(t, pin)
	digest := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "farol.profile-marker/1\n%s\n%s\n%s", id["device"], id["inode"], data)))
	metadata := []byte("{\"fixture\":true}\n")
	artifactFile := filepath.Join(home, "artifact.json")
	must(os.WriteFile(artifactFile, metadata, 0600))
	app, artifact := open(filepath.Join(home, "Farol.app")), open(artifactFile)
	archive := bytes.Repeat([]byte{1}, 123)
	m := transportManifest()
	m.ArchiveSha256 = fmt.Sprintf("%x", sha256.Sum256(archive))
	must(os.WriteFile(filepath.Join(home, m.ArchiveName), archive, 0600))
	raw, err := json.Marshal(installationFrame(t, home, digest, m, app, artifact, metadata))
	must(err)
	request, err := inputnative.DecodeClosedUpdate(raw, m.BuildID)
	must(err)
	files := native.PackageFiles{Home: home, Location: "legacy", Binding: binding, Application: app, Metadata: artifact,
		Private: open(request.PrivateDirectory), Recovery: open(request.RecoveryParent), RecoveryID: request.RecoveryID, Selection: request.Selection}
	if scenario != "" {
		if scenario == occupiedCrossed {
			// Identical bytes on a different inode must fail before the claim.
			other := filepath.Join(home, "other.json")
			must(os.WriteFile(other, metadata, 0600))
			files.Metadata = open(other)
		}
		checkOccupiedTransport(t, files, raw, m.BuildID, lock, scenario)
		current, err := os.ReadFile(marker)
		must(err)
		if !bytes.Equal(current, data) {
			t.Fatal("profile marker changed")
		}
		for _, path := range []string{files.Recovery.Name(), files.Private.Name(), filepath.Join(home, "Applications/Farol.app"), filepath.Join(filepath.Dir(state), "installed-updates")} {
			entries, err := os.ReadDir(path)
			must(err)
			if len(entries) != 0 {
				t.Fatalf("unexpected installation effects in %s", path)
			}
		}
		return
	}
	check := func(wantClaim bool) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var result error
		if runtime.GOOS == "darwin" {
			service := container.ReleaseInstallation(m.BuildID, request, native.NewPackageLoan(files))
			result = service.WithOwner(ctx, request.Source, request.ArchivePath, request.Manifest, func(context.Context, deliverysvc.LocalUpdate) error {
				t.Fatal("entered installation while Computer was held")
				return nil
			})
		} else {
			// The package path is Darwin only. Exercise the same physical
			// lifetime composition without the preceding package checks.
			result = container.ReleaseInitiator(request.ProfileMarkerSHA256).Local(ctx, home, "legacy", binding, func(context.Context, *native.LocalOwners) error {
				t.Fatal("entered local owner while Computer was held")
				return nil
			})
		}
		if result == nil || errors.Is(result, unix.EWOULDBLOCK) != wantClaim || ctx.Err() != nil {
			t.Fatalf("want claim=%t, result=%v, context=%v", wantClaim, result, ctx.Err())
		}
	}
	check(true)
	must(os.WriteFile(marker, bytes.Replace(data, []byte("original"), []byte("different"), 1), 0600))
	check(false)
	must(os.WriteFile(marker+".new", data, 0600))
	must(os.Rename(marker+".new", marker))
	check(false)
}

func checkOccupiedTransport(t *testing.T, files native.PackageFiles, raw []byte, buildID string, lock *os.File, scenario string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exe, err := os.Executable()
	must(err)
	b := files.Binding
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestInstallationTransport$", "--", "installation-child",
		"--profile", b.ProfileID, "--profile-root", b.Root, "--profile-device", fmt.Sprint(b.Device),
		"--profile-inode", fmt.Sprint(b.Inode), "--expected-build", buildID)
	cmd.Dir = files.Home
	cmd.Env = append(os.Environ(), "FAROL_INSTALLATION_CASE="+scenario)
	frame, writer, err := os.Pipe()
	must(err)
	defer frame.Close()
	defer writer.Close()
	ready, signal, err := os.Pipe()
	must(err)
	defer ready.Close()
	defer signal.Close()
	resume, err := cmd.StdinPipe()
	must(err)
	defer resume.Close()
	cmd.ExtraFiles = []*os.File{frame, files.Application, files.Metadata, files.Private, files.Recovery, signal}
	var out, diagnostics bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	must(cmd.Start())
	_ = signal.Close()
	_ = frame.Close()
	_, writeErr := writer.Write(raw)
	_ = writer.Close()
	var ack [1]byte
	n, readErr := ready.Read(ack[:])
	unlockErr := unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	_ = resume.Close()
	err = cmd.Wait()
	if ctx.Err() != nil || writeErr != nil || n != 1 || ack[0] != 1 || readErr != nil || unlockErr != nil ||
		cmd.ProcessState.ExitCode() != 79 || out.Len() != 0 || diagnostics.Len() != 0 {
		t.Fatalf("busy exit=%v write=%v signal=%v read=%v unlock=%v stdout=%q stderr=%q", err, writeErr, ack, readErr, unlockErr, out.String(), diagnostics.String())
	}
	events, err := os.ReadFile(filepath.Join(files.Home, "entries"))
	must(err)
	want := "bind\nclaim\nbusy\n"
	if scenario == occupiedCrossed {
		want = "bind\nclaim\nrefused\n"
	}
	if string(events) != want {
		t.Fatalf("unexpected claims: %q", events)
	}
}
