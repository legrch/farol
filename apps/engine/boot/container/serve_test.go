package container

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"golang.org/x/sys/unix"
)

// A launch with trusted Shell support connects its selection to the ingress;
// one with unusable support starts without a Shell. The support names the test
// binary as backend: a start only verifies it and runs no Shell.
func TestNativeRuntimeStartConnectsTheLaunchShell(t *testing.T) {
	if goruntime.GOOS != "darwin" {
		t.Skip("macOS: the Shell support pins Seatbelt, its profiles and the macOS build")
	}
	seed := startTraceSeed(t)
	if goruntime.GOARCH != "arm64" {
		t.Skip("the Shell factory admits arm64 only")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FAROL_TEST_START_SHELL") == "" {
		runShellStartChild(t, filepath.Dir(seed.Profile.Root), self)
		return
	}
	pin := func(path string) nativeprocess.ExecutablePin {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return nativeprocess.ExecutablePin{Path: path, SHA256: hex.EncodeToString(sum[:])}
	}
	version, err := exec.Command("/usr/sbin/sysctl", "-n", "kern.osversion").Output()
	if err != nil {
		t.Fatal(err)
	}
	build := strings.TrimSpace(string(version))
	bundle := filepath.Dir(self)
	var st unix.Stat_t
	if err := unix.Lstat(bundle, &st); err != nil {
		t.Fatal(err)
	}
	fixtureSHA := strings.Repeat("a", 64)
	binary := pin(self)
	support := nativeprocess.RootScopedPlatformSupport{ReleaseID: "native-fixture-not-release", QualificationSHA256: fixtureSHA, CompilerSHA256: fixtureSHA,
		OS: "darwin", OSBuild: build, Architecture: goruntime.GOARCH, Compiler: "approved-roots-seatbelt-v1", FilesystemClass: "system-apfs-kernel-mount-boundaries-v1", HostTrust: "protected-host-pathnames-v1",
		Backend: binary, Mechanism: pin("/usr/bin/sandbox-exec"),
		Imports: []nativeprocess.ExecutablePin{pin("/System/Library/Sandbox/Profiles/dyld-support.sb")}, Executables: []nativeprocess.ExecutablePin{pin("/bin/bash")},
		ProtectedBundle: &nativeprocess.ProtectedBundle{Path: bundle, Identity: authority.RootIdentity{Device: fmt.Sprint(st.Dev), Inode: fmt.Sprint(st.Ino)}}}
	for name, usable := range map[string]bool{"usable": true, "unusable": false} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			launch.Shell = &shellinfra.Config{}
			if usable {
				launch.Shell = &shellinfra.Config{RuntimeID: launch.ChildLaunchID, Home: launch.Home, Support: support}
			}
			runtime, err := composed(launch, "generation-1")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Error(err)
				}
			}()
			if (runtime.computer().ingress.processes != nil) != usable {
				t.Error("Shell selection", usable)
			}
		})
	}
}

// runShellStartChild runs the Shell start from a copy of this binary beside the
// profiles: the Shell support refuses a backend under a world-writable
// directory, which is where go test may have built it.
func runShellStartChild(t *testing.T, parent, self string) {
	t.Helper()
	bundle, err := os.MkdirTemp(parent, "retirement-shell-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(bundle); err != nil {
			t.Error(err)
		}
	})
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	backend := filepath.Join(bundle, "farol-backend")
	if err := os.WriteFile(backend, data, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	child := exec.CommandContext(ctx, backend, "-test.run=^TestNativeRuntimeStartConnectsTheLaunchShell$", "-test.v", "-ingress-native")
	child.Env = append(os.Environ(), "FAROL_TEST_START_SHELL=1")
	output, err := child.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("--- PASS: TestNativeRuntimeStartConnectsTheLaunchShell/usable")) {
		t.Fatalf("the Shell start did not pass in its own process: %v\n%s", err, output)
	}
}

// composed is NewNativeRuntime over a tunnel of its own.
func composed(launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) (*container, error) {
	client, desktop := Tunnel()
	return NewNativeRuntime(context.Background(), launch, generation, BuildID, client, desktop)
}
