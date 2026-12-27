//go:build darwin || linux

package startup_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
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

var transportSource = release.Build{Version: "0.1.0-owner.beta.1", BuildID: strings.Repeat("1", 64), Digest: strings.Repeat("2", 64)}

// Exercise the command and real borrowed descriptors in a fresh process.
// Apply is synthetic except for the real composition refusing an unrelated
// temporary root. No installed profile or helper runs.
func TestInstallationTransport(t *testing.T) {
	if len(os.Args) >= 4 && os.Args[2] == "--" && os.Args[3] == "installation-child" {
		runInstallationChild(os.Args[4:])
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
			identity := func(f *os.File) map[string]string {
				st, err := descriptor.Stat(int(f.Fd()))
				must(err)
				return map[string]string{"device": fmt.Sprint(st.Dev), "inode": fmt.Sprint(st.Ino)}
			}
			m := selection.Manifest{
				Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: selection.OwnerBeta,
				Product: "Farol", BundleID: "io.github.legrch.farol", Version: "0.2.0-owner.beta.1", BuildVersion: "15",
				SourceCommit: strings.Repeat("c", 40), SourceTreeDigest: strings.Repeat("d", 64),
				BuildID: strings.Repeat("b", 64), ArtifactSha256: strings.Repeat("e", 64), ArchiveSha256: strings.Repeat("f", 64),
				ArchiveName: "Farol-0.2.0-owner.beta.1-darwin-arm64.zip", ArchiveSize: 123, Platform: "darwin", Arch: "arm64", Signing: "unsigned",
			}
			wire := map[string]any{
				"profileMarkerSha256": strings.Repeat("5", 64),
				"schema":              "farol.closed-update/1", "recoveryId": strings.Repeat("4", 32), "archivePath": filepath.Join(root, m.ArchiveName),
				"manifest": m, "privateDirectory": filepath.Join(root, "private"), "recoveryParent": filepath.Join(root, "recovery"),
				"expectedSource": map[string]string{"version": transportSource.Version, "buildId": transportSource.BuildID, "digest": transportSource.Digest},
				"selection": map[string]any{
					"schema": "farol.closed-package/1", "appPath": app.Name(), "artifactFile": artifact.Name(),
					"appIdentity": identity(app), "artifactIdentity": identity(artifact), "metadataSha256": fmt.Sprintf("%x", sha256.Sum256(metadata)),
					"expected": map[string]string{"version": m.Version, "buildVersion": m.BuildVersion, "buildId": m.BuildID, "sourceCommit": m.SourceCommit, "sourceTreeDigest": m.SourceTreeDigest, "artifactSha256": m.ArtifactSha256},
				},
			}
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
			id := identity(open("."))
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
			want := map[string]string{"schema": "farol.closed-update-result/1", "status": "verified_closed", "operationId": transportID, "buildId": m.BuildID, "artifactSha256": m.ArtifactSha256}
			var got map[string]string
			if diagnostics.Len() != 0 || bytes.Count(out.Bytes(), []byte("\n")) != 1 || !bytes.HasSuffix(out.Bytes(), []byte("\n")) || json.Unmarshal(out.Bytes(), &got) != nil || !maps.Equal(got, want) {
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
			if os.Getenv("FAROL_INSTALLATION_CASE") == "different result" {
				op.Target.Digest = op.Source.Digest
			}
			return &deliverysvc.ApplyResult{Operation: op, Helper: release.HelperSelfIdentity{PID: 42, ProcessStart: "fixture"}}, nil
		},
	}))
	if os.Getenv("FAROL_INSTALLATION_CASE") == "unrelated site" {
		command = updatercommand.NewInstallation(container.ReleaseClosedInstallation(buildID))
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
