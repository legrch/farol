//go:build darwin || linux

package container

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/modules/chat/domain/bridge"
	"github.com/legrch/farol/modules/chat/domain/handoff"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/result"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/delivery"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	"github.com/legrch/farol/modules/computer/domain/authority"
	nativeprocess "github.com/legrch/farol/modules/computer/infra/process"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

var ingressNative = flag.Bool("ingress-native", false, "Run the Lead-owned disposable normal CLI composition journey")

// recordNativeTerminal runs the composed terminal record under its former boot
// name and signature; the native fixtures record their terminal facts with it.
func recordNativeTerminal(ctx context.Context, profile profile.Binding, in wire.CoreTerminalObservation, acknowledge func(wire.CoreRetirementAcknowledged) error) error {
	var reply func(store.RecoveryAcknowledgement) error
	if acknowledge != nil {
		reply = func(a store.RecoveryAcknowledgement) error {
			return acknowledge(wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest})
		}
	}
	_, err := chatInspection().Record(ctx, chatinspection.RecordCommand{Profile: recovery.RecoveryProfile(profile), Acknowledge: reply,
		Observation: capability.TerminalObservation{HandoffID: in.HandoffId, ReceiptDigest: in.ReceiptDigest, AckDigest: in.AckDigest, BackendGeneration: in.BackendGeneration,
			HostLifetimeID: in.HostLifetimeId, ChildLaunchID: in.ChildLaunchId, ExitCode: in.ExitCode, Signal: in.Signal, Forced: in.Forced}})
	return err
}

// Real disposable native stores and boot composition; terminal facts are explicit
// fixtures here. Actual child close/recorder is covered by the TS host integration.
func retirementStorageFixture(t *testing.T, mutations bool) (NativeLaunch, *nativeRuntime) {
	return retirementStorageFixtureAt(t, mutations, false)
}
func retirementStorageFixtureAt(t *testing.T, mutations, desktopLayout bool, desktopName ...string) (NativeLaunch, *nativeRuntime) {
	return retirementStorageFixtureOwnerAt(t, mutations, desktopLayout, "owner", false, desktopName...)
}

func retirementStorageFixtureOwnerAt(t *testing.T, mutations, desktopLayout bool, ownerID string, retain bool, desktopName ...string) (NativeLaunch, *nativeRuntime) {
	t.Helper()
	return retirementStorageFixtureAs(t, mutations, desktopLayout, ownerID, retain, func(*NativeLaunch) {}, desktopName...)
}

// retirementStorageFixtureAs changes the launch before its runtime is built.
func retirementStorageFixtureAs(t *testing.T, mutations, desktopLayout bool, ownerID string, retain bool, change func(*NativeLaunch), desktopName ...string) (NativeLaunch, *nativeRuntime) {
	t.Helper()
	if !*ingressNative {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
	parent := filepath.Join("..", "..", "_output", "tmp")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "retirement-boot-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	cleanupRoot := root
	t.Cleanup(func() {
		if !retain && !t.Failed() {
			if err := os.RemoveAll(cleanupRoot); err != nil {
				t.Error(err)
			}
		}
	})
	if desktopLayout {
		name := "Farol Dev"
		if len(desktopName) == 1 {
			name = desktopName[0]
		}
		root = filepath.Join(root, name, "farol-state", "go-core")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, child := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if mutations {
		if err := os.Mkdir(filepath.Join(root, "computer", "mutations"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch := NativeLaunch{Profile: profile.Binding{ProfileID: "retirement-profile", Root: root, Device: uint64(st.Dev), Inode: st.Ino}, OwnerID: ownerID, ComputerID: "computer", Home: root, StoreMode: "create", HostLifetimeID: "host-1", ChildLaunchID: "child-1"}
	launch.SettingsMutations = mutations
	if mutations {
		launch.Profile.ProfileID = "00000000-0000-4000-8000-000000000001"
		launch.ComputerID = "00000000-0000-4000-8000-000000000002"
		if desktopLayout {
			launch.Profile.ProfileID = freshEmptyRecoveryFixtureUUID(t)
			launch.ComputerID = freshEmptyRecoveryFixtureUUID(t)
		}
	}
	change(&launch)
	runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
	if err != nil {
		t.Fatal(err)
	}
	if mutations {
		withDeliveryStore(t, runtime, &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}})
	}
	t.Cleanup(func() {
		if err := runtime.Close(); err != nil {
			t.Error(err)
		}
	})
	return launch, runtime
}
func preparedTerminal(t *testing.T, runtime *nativeRuntime) wire.CoreTerminalObservation {
	t.Helper()
	prepared := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
	if prepared.Status != "ok" {
		t.Fatalf("prepare: %+v", prepared)
	}
	var publication wire.CoreRetirementPrepared
	if json.Unmarshal(prepared.Data, &publication) != nil {
		t.Fatal("prepare decode")
	}
	ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest})
	if ack.Status != "ok" {
		t.Fatalf("ACK: %+v", ack)
	}
	var known wire.CoreRetirementAcknowledged
	if json.Unmarshal(ack.Data, &known) != nil {
		t.Fatal("ACK decode")
	}
	if repeated := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-2"}); repeated.Status == "ok" {
		t.Fatal("prepare replay")
	}
	if repeated := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: publication.HandoffId, ReceiptDigest: publication.ReceiptDigest}); repeated.Status == "ok" {
		t.Fatal("ACK replay")
	}
	if err := runtime.Close(); err != nil {
		t.Fatal(err)
	}
	return wire.CoreTerminalObservation{HandoffId: known.HandoffId, ReceiptDigest: known.ReceiptDigest, AckDigest: known.AckDigest, BackendGeneration: "generation-1", HostLifetimeId: "host-1", ChildLaunchId: "child-1", ExitCode: "0", Signal: "", Forced: false}
}

// requireHandoffNames requires the Chat root's handoff names to be exactly the
// claim, pairs complete steps and the space-separated extra names.
func requireHandoffNames(t *testing.T, launch NativeLaunch, pairs int, extra string) {
	t.Helper()
	want := append([]string{"chat-handoff.claim"}, strings.Fields(extra)...)
	for index := 1; index <= pairs; index++ {
		want = append(want, fmt.Sprintf("chat-handoff-%04d.attempt", index), fmt.Sprintf("chat-handoff-%04d.commit", index))
	}
	entries, err := os.ReadDir(filepath.Join(launch.Profile.Root, "chat"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "chat-handoff") {
			got = append(got, entry.Name())
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("handoff names %v, want %v", got, want)
	}
}

// creationRefusal makes every create directly in dir fail, as ENOSPC would,
// until restore. macOS sets the owner's immutable flag; Linux lets only root set
// one, so the write permission is withdrawn there.
func creationRefusal(dir string) (refuse, restore func() error) {
	if goruntime.GOOS == "darwin" {
		flags := func(value string) func() error {
			return func() error { return exec.Command("/usr/bin/chflags", value, dir).Run() }
		}
		return flags("uchg"), flags("nouchg")
	}
	mode := func(value os.FileMode) func() error {
		return func() error { return os.Chmod(dir, value) }
	}
	return mode(0500), mode(0700)
}

// heldDescriptors identifies every open descriptor by number and file.
func heldDescriptors() map[[3]uint64]bool {
	held := map[[3]uint64]bool{}
	var st unix.Stat_t
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &st) == nil {
			held[[3]uint64{uint64(fd), uint64(st.Dev), st.Ino}] = true
		}
	}
	return held
}

// newDescriptors lists the numbers open now that before did not hold. A count
// would also move when the finalizer closes a file an earlier test dropped.
func newDescriptors(before map[[3]uint64]bool) (fds []uint64) {
	for held := range heldDescriptors() {
		if !before[held] {
			fds = append(fds, held[0])
		}
	}
	return fds
}

// startProbe is a start context that sees which module constructor consults
// it. It records the start as a trace and can act on, or end, exactly one
// step, so a step with no file of its own to damage still has a position
// without a production seam. The constructors are named by package and
// function, which a move of the composition keeps.
type startProbe struct {
	context.Context
	root   string
	cancel string // the step whose consultations are answered as cancelled
	on     string // the step whose first consultation runs act
	act    func()
	seen   map[string]bool
	trace  []string
}

// startSteps names each constructor's trace entry and function.
var startSteps = map[string]string{
	"fresh claim":      "modules/chat/infra/native/fresh.Start",
	"handoff store":    "modules/chat/infra/repos/handoff.New",
	"handoff open":     "modules/chat/app/services/handoff.(*Service).Open",
	"journal":          "modules/chat/infra/repos/lifecycle.New",
	"results":          "modules/chat/infra/result.NewNative",
	"chat lifecycle":   "modules/chat/app/services/lifecycle.New",
	"mutation store":   "modules/computer/infra/repos/mutation.New",
	"mutation history": "modules/computer/infra/repos/mutation.(*Repository).FreshHistory",
	"staging baseline": "modules/computer/infra/repos/mutation.(*Repository).StagingBaseline",
	// Only a retirement replaces a journal; no start reaches it.
	"journal replacement": "modules/chat/infra/repos/lifecycle.(*disk).replace",
}

func newStartProbe(root string) *startProbe {
	return &startProbe{Context: context.Background(), root: root, seen: map[string]bool{}}
}

// ignore keeps the files the profile already holds out of the trace.
func (p *startProbe) ignore(t *testing.T) {
	t.Helper()
	for _, name := range stateFiles(t, p.root) {
		p.seen[name] = true
	}
}

// Done is nil, so no context derived from the probe watches it.
func (p *startProbe) Done() <-chan struct{} { return nil }

func (p *startProbe) Err() error {
	var pcs [64]uintptr
	frames := goruntime.CallersFrames(pcs[:goruntime.Callers(2, pcs[:])])
	var stack []string
	for {
		frame, more := frames.Next()
		for step, function := range startSteps {
			if strings.HasSuffix(frame.Function, "/"+function) {
				stack = append(stack, step)
			}
		}
		if !more {
			break
		}
	}
	p.files()
	cancelled := false
	for _, step := range slices.Backward(stack) {
		if !p.seen[step] {
			p.seen[step] = true
			p.trace = append(p.trace, step)
			if step == p.on {
				p.act()
			}
		}
		cancelled = cancelled || step == p.cancel
	}
	if cancelled {
		return context.Canceled
	}
	return nil
}

// files appends what appeared under the profile since the last look. It runs
// inside the composition, so it reports nothing and ignores a vanished entry.
func (p *startProbe) files() {
	var found []string
	_ = filepath.WalkDir(p.root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			if name, err := filepath.Rel(p.root, path); err == nil && !p.seen[name] {
				found = append(found, stateName(name))
				p.seen[name] = true
			}
		}
		return nil
	})
	slices.Sort(found)
	p.trace = append(p.trace, slices.Compact(found)...)
}

// stateName hides the per-run parts of a state file's path.
func stateName(name string) string {
	parts := strings.Split(name, string(filepath.Separator))
	for i, part := range parts {
		if i < len(parts)-1 && strings.HasPrefix(part, "fresh-") {
			parts[i] = "fresh-*"
		}
		if strings.HasSuffix(part, ".tmp") {
			parts[i] = "*.tmp"
		}
	}
	return strings.Join(parts, "/")
}

func stateFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, path)
		out = append(out, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// emptyProfileLaunch is a first-provisioning launch with Settings mutations
// over a never-used profile beside the seed's own.
func emptyProfileLaunch(t *testing.T, seed NativeLaunch) NativeLaunch {
	t.Helper()
	root, err := os.MkdirTemp(filepath.Dir(seed.Profile.Root), "retirement-empty-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			_ = os.RemoveAll(root)
		}
	})
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, child := range []string{"computer", "chat", "task", filepath.Join("computer", "mutations")} {
		if err := os.Mkdir(filepath.Join(root, child), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var st unix.Stat_t
	if err := unix.Lstat(root, &st); err != nil {
		t.Fatal(err)
	}
	launch := seed
	launch.Profile.ProfileID, launch.ComputerID = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	launch.Profile.Root, launch.Home, launch.Profile.Device, launch.Profile.Inode = root, root, uint64(st.Dev), st.Ino
	launch.SettingsMutations = true
	return launch
}

// startTraceSeed warms the process once, so later descriptor counts compare
// only what one composition owns.
func startTraceSeed(t *testing.T) NativeLaunch {
	t.Helper()
	seed, warm := retirementStorageFixture(t, true)
	if err := warm.Close(); err != nil {
		t.Fatal(err)
	}
	return seed
}

// The last steps of a start open no file, so a failed start is read from the
// owners it had recorded. The Settings step rechecks the profile roots before
// it connects the ingress, history runs before the Codex read, and both run
// before a fresh session rechecks its claim.
func TestNativeRuntimeLateStartStepsRunInOrder(t *testing.T) {
	seed := startTraceSeed(t)
	damageRoots := func(t *testing.T, launch NativeLaunch) {
		if err := os.Chmod(filepath.Join(launch.Profile.Root, "task"), 0750); err != nil {
			t.Error(err)
		}
	}
	loseClaim := func(t *testing.T, launch NativeLaunch) {
		claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
		if err := os.Rename(claim, claim+".retained"); err != nil {
			t.Error(err)
		}
	}
	type recorded struct{ delivery, connected, history, read bool }
	for name, row := range map[string]struct {
		settings, fresh bool
		at, want        string
		damage          func(*testing.T, NativeLaunch)
		recorded        recorded
	}{
		// The edit delivery is composed with the folder commands, after this check.
		"settings-recheck":            {settings: true, at: "staging baseline", damage: damageRoots, want: "PROFILE_ROOT_REFUSED"},
		"history-before-codex-read":   {at: "chat lifecycle", damage: damageRoots, want: "PROFILE_ROOT_REFUSED"},
		"codex-read-before-the-claim": {fresh: true, at: "chat lifecycle", damage: loseClaim, want: "FRESH_SESSION_CLAIM_UNCONFIRMED", recorded: recorded{history: true, read: true}},
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			launch.SettingsMutations = row.settings
			// The settings route needs the writer of the state directory.
			if row.settings {
				launch = statefulLaunch(t, launch)
			}
			launch.CodexRead = &NativeCodexReadSelection{HostID: "codex", TrustedTemp: filepath.Join(launch.Profile.Root, "tmp")}
			if row.fresh {
				launch.StartupMode = "fresh"
			}
			probe := newStartProbe(launch.Profile.Root)
			probe.on, probe.act = row.at, func() { row.damage(t, launch) }
			probe.ignore(t)
			before := heldDescriptors()
			qualified, err := profile.Qualify(launch.Profile)
			if err != nil {
				t.Fatal(err)
			}
			state := &nativeRuntime{buildID: BuildID, owners: owners{profile: qualified}, lifetime: desktop.NewLifetime(probe)}
			if err := state.start(probe, launch, "generation-1"); err == nil || err.Error() != row.want {
				t.Errorf("failure %v", err)
			}
			got := recorded{delivery: state.settingsDelivery != nil, connected: state.ingress.mutations != nil, history: state.history != nil, read: state.codexRead != nil}
			if got != row.recorded || (state.ingress.codexRead != nil) != got.read || (state.historyAuthority != nil) != got.history || (state.retiredArchive != nil) != got.history {
				t.Errorf("recorded %+v", got)
			}
			// The lost claim or the damaged root may also fail Close.
			_ = state.Close()
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v", leaked)
			}
		})
	}
}

// A launch with trusted Shell support connects its selection to the ingress;
// one with unusable support starts without a Shell. The support names the test
// binary as backend and watchdog: a start only verifies it and runs no Shell.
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
	source := []byte("fixture watchdog source; never run")
	sum := sha256.Sum256(source)
	sourceSHA := hex.EncodeToString(sum[:])
	binary := pin(self)
	support := nativeprocess.RootScopedPlatformSupport{ReleaseID: "native-fixture-not-release", QualificationSHA256: sourceSHA, CompilerSHA256: sourceSHA,
		OS: "darwin", OSBuild: build, Architecture: goruntime.GOARCH, Compiler: "approved-roots-seatbelt-v1", FilesystemClass: "system-apfs-kernel-mount-boundaries-v1", HostTrust: "protected-host-pathnames-v1",
		Backend: binary, Watchdog: binary, Mechanism: pin("/usr/bin/sandbox-exec"), WatchdogSourceSHA256: sourceSHA,
		Imports: []nativeprocess.ExecutablePin{pin("/System/Library/Sandbox/Profiles/dyld-support.sb")}, Executables: []nativeprocess.ExecutablePin{pin("/bin/bash")},
		ProtectedBundle: &nativeprocess.ProtectedBundle{Path: bundle, Identity: authority.RootIdentity{Device: fmt.Sprint(st.Dev), Inode: fmt.Sprint(st.Ino)}}}
	for name, usable := range map[string]bool{"usable": true, "unusable": false} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			launch.Shell = &shellinfra.Config{}
			if usable {
				launch.Shell = &shellinfra.Config{RuntimeID: launch.ChildLaunchID, Home: launch.Home, Support: support,
					Watchdog: nativeprocess.WatchdogSelection{Executable: binary, Source: source, SourceSHA256: sourceSHA}}
			}
			runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Error(err)
				}
			}()
			if (runtime.ingress.processes != nil) != usable {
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

// ownDescriptor is the one descriptor of this process that refers to path.
func ownDescriptor(t *testing.T, path string) int {
	t.Helper()
	var named, held unix.Stat_t
	if err := unix.Lstat(path, &named); err != nil {
		t.Fatal(err)
	}
	var found []int
	for fd := 0; fd < 1024; fd++ {
		if unix.Fstat(fd, &held) == nil && held.Dev == named.Dev && held.Ino == named.Ino {
			found = append(found, fd)
		}
	}
	if len(found) != 1 {
		t.Fatal("descriptors of", path, found)
	}
	return found[0]
}

// Every owner of a composed runtime whose release can fail is made to fail, by
// losing its own descriptor beneath it. Each later owner is still released and
// Close reports every failure in the order of the steps, which is therefore
// the release order: stage, self-test custody, ingress withdrawal, results,
// journal, access store, handoff store or fresh claim, mutation store, profile.
func TestNativeRuntimeCloseReleasesEveryOwnerInOrder(t *testing.T) {
	seed := startTraceSeed(t)
	// The stage owner and the profile report the same lost close.
	const profileClose, custodyClose = "PROFILE_CLEANUP_UNKNOWN", "custody close unconfirmed"
	stores := []string{profileClose, custodyClose, "CHAT_RESULT_STORAGE_UNKNOWN", "CHAT_JOURNAL_UNAVAILABLE",
		"COMPUTER_AUTHORITY_STORE_UNAVAILABLE (authority-store)"}
	const mutationClose = "COMPUTER_MUTATION_STORE_UNAVAILABLE"
	for name, want := range map[string][]string{
		"host":  append(slices.Clone(stores), "CHAT_HANDOFF_STORE_UNKNOWN", mutationClose, profileClose),
		"fresh": append(slices.Clone(stores), "FRESH_SESSION_CLAIM_UNCONFIRMED", "close fresh-session-claim: bad file descriptor", mutationClose, profileClose),
	} {
		t.Run(name, func(t *testing.T) {
			launch := emptyProfileLaunch(t, seed)
			if name == "fresh" {
				launch.StartupMode = "fresh"
			}
			before := heldDescriptors()
			composed, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			root := launch.Profile.Root
			chat := filepath.Join(root, "chat")
			custody := filepath.Join(chat, "chat-handoff.claim")
			if composed.fresh != nil {
				chat, custody = composed.fresh.Root().Path, filepath.Join(chat, "fresh-session.claim")
			}
			// The stage owner keeps the close failure of a descriptor it lent.
			if err := composed.stageOwner.Run(context.Background(), func(_ context.Context, fd int, _ port.Root) error {
				return unix.Close(fd)
			}); err == nil {
				t.Fatal("lost stage descriptor accepted")
			}
			ledger := viewMutations(composed.mutations)
			underLedgerGate(ledger, func() {
				held := selftestsvc.RunFixtureFor(context.Background(), ledger.selftest, "", "", func() {})
				editRun(held, func(r *selftestsvc.RunFixture) { r.ScratchCustody = closeFailingCustody{} })
				ledger.staging().SetRun(held)
			})
			var owned []int
			for _, path := range []string{
				filepath.Join(chat, "chat-results", "chat-results.claim"),
				filepath.Join(chat, "chat-lifecycle.claim"),
				filepath.Join(root, "computer", "computer-access.lock"),
				filepath.Join(root, "computer", ".mutation-writer.lock"),
				custody,
				filepath.Join(root, "task"),
			} {
				owned = append(owned, ownDescriptor(t, path))
			}
			for _, fd := range owned {
				if err := unix.Close(fd); err != nil {
					t.Fatal(err)
				}
			}
			closed := composed.Close()
			if closed == nil || closed.Error() != strings.Join(want, "\n") {
				t.Errorf("close failures:\n%q", strings.Split(fmt.Sprint(closed), "\n"))
			}
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Fatalf("descriptors left open %v", leaked)
			}
		})
	}
}

func currentDeliveryStore(launch NativeLaunch) *deliveryStoreFixture {
	return &deliveryStoreFixture{value: delivery.Snapshot{Revision: 1, Current: delivery.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 1}}}
}

func chatJournalBytes(t *testing.T, launch NativeLaunch) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// requireNoSuccessor requires that the closed runtime's profile admits no next
// generation, even with the previous host's drain confirmed.
func requireNoSuccessor(t *testing.T, launch NativeLaunch) {
	t.Helper()
	launch.StoreMode, launch.HostLifetimeID, launch.ChildLaunchID, launch.PreviousHostDrainConfirmed = "open", "host-2", "child-2", true
	next, err := NewNativeRuntime(context.Background(), launch, "generation-2", BuildID)
	if next != nil {
		_ = next.Close()
		t.Fatal("a successor was admitted without a handoff")
	}
	if err == nil {
		t.Fatal("missing refusal")
	}
}

// requireSpentRetirement requires the one attempt to stay claimed with nothing
// to acknowledge and no handoff step on disk.
func requireSpentRetirement(t *testing.T, launch NativeLaunch, runtime *nativeRuntime) {
	t.Helper()
	if again := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "second-handoff"}); again.Status != "refused" || again.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("second prepare", again)
	}
	ack := retirementCall(t, runtime, "core.retirement.ack", wire.CoreRetirementACK{HandoffId: "handoff-1", ReceiptDigest: strings.Repeat("a", 64)})
	if ack.Status != "refused" || ack.Code != "CHAT_HANDOFF_REFUSED" {
		t.Fatal("nothing was published to acknowledge", ack)
	}
	requireHandoffNames(t, launch, 0, "")
}

// statefulLaunch gives a launch its state directory, so that the runtime serves
// the settings document.
func statefulLaunch(t *testing.T, launch NativeLaunch) NativeLaunch {
	t.Helper()
	directory, err := os.MkdirTemp(filepath.Dir(launch.Profile.Root), "retirement-state-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !t.Failed() {
			_ = os.RemoveAll(directory)
		}
	})
	launch.StateDirectory = directory
	return launch
}

// documentQuiesced asks for a state later than any: only a retired document
// answers without one.
func documentQuiesced(t *testing.T, runtime *nativeRuntime) bool {
	t.Helper()
	out, err := documentNext(context.Background(), runtime, 100*time.Millisecond)
	if err != nil {
		t.Fatal("poll", err)
	}
	return out.Status == "unavailable" && out.Code == "settings_document_quiet"
}

// A failure at each position of the freeze sequence ends it there: the steps
// before it ran, none after it did, the Chat journal is retired only by a
// failure after its retirement, nothing is published and no successor is
// admitted. Step 7, the freeze of Chat admissions, fails only where step 8
// would fail too, so it leaves no trace of its own here:
// TestRetirementFreezesChatAdmissionsBeforeItsRetirement observes it.
func TestNativeRetirementFailedStepAtEachPositionEndsTheSequence(t *testing.T) {
	seed := startTraceSeed(t)
	const none = 11
	type owners struct {
		launch  NativeLaunch
		runtime *nativeRuntime
		reader  *nativeCodexReadFixture
		store   *deliveryStoreFixture
	}
	for name, row := range map[string]struct {
		failed int
		fault  func(*testing.T, *owners)
	}{
		"none": {failed: none},
		"task-reads": {failed: 1, fault: func(t *testing.T, o *owners) {
			o.reader.profiles.open = func() (*TaskProfile, error) {
				o.reader.opens.Add(1)
				return o.reader.source.publication.f.profile, task.ErrUnknown
			}
			out, err := o.runtime.ReadSelectedCodex(context.Background(), thread.Request{})
			nativeReadCode(t, out, err, "TASK_OBSERVATION_UNKNOWN")
		}},
		"computer-ingress": {failed: 2, fault: func(_ *testing.T, o *owners) {
			o.runtime.ingress.guard.mu.Lock()
			defer o.runtime.ingress.guard.mu.Unlock()
			o.runtime.ingress.rootState().SetRevision(math.MaxUint64)
		}},
		"settings-delivery": {failed: 4, fault: func(t *testing.T, o *owners) {
			withDeliveryStore(t, o.runtime, deliveryLoadFault{o.store, errors.New("controlled unsettled Settings snapshot")})
		}},
		"process-drain": {failed: 5, fault: func(_ *testing.T, o *owners) {
			ledger := viewMutations(o.runtime.mutations)
			// An attempt without a collector cannot be joined.
			underLedgerGate(ledger, func() {
				ledger.fixture().Put("unjoined", &settingsMutationOperation{Process: processsvc.Fixture{}.Attempt()})
			})
		}},
		"mutations": {failed: 6, fault: func(t *testing.T, o *owners) {
			parent := viewMutations(o.runtime.mutations).selftest
			if !beginParent(parent, "unknown-parent", func() {}) {
				t.Fatal("parent refused")
			}
			finishParent(parent, true)
		}},
		"chat-admissions": {failed: 7, fault: func(t *testing.T, o *owners) {
			reader := newNativeCodexReadFixture(t)
			lost, _ := nativeReadEmptyRetirement(t, reader)
			peer := reader.source.publication.ingress.peer
			scope := journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}
			physical, err := browser.New(context.Background(), browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, &chatComputerPhysical{}, chatComputerClock{})
			if err != nil {
				t.Fatal(err)
			}
			memory, err := result.NewMemory(context.Background(), scope, result.TextLimits())
			if err != nil {
				t.Fatal(err)
			}
			unsettled, err := chatlifecycle.New(context.Background(), scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: refusingRetirementJournal{lost}, Browser: physical, Results: memory, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := retired(unsettled, context.Background()); err == nil {
				t.Fatal("retirement settled")
			}
			if _, err := unsettled.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{}); err == nil {
				t.Fatal("unsettled admissions froze")
			}
			o.runtime.chat = unsettled
		}},
		"chat-retirement": {failed: 8, fault: func(t *testing.T, o *owners) {
			refuse, allow := creationRefusal(filepath.Join(o.launch.Profile.Root, "chat"))
			t.Cleanup(func() {
				if err := allow(); err != nil {
					t.Error("restore the Chat directory:", err)
				}
			})
			if err := refuse(); err != nil {
				t.Fatal(err)
			}
		}},
		"browser-polling": {failed: 9, fault: func(t *testing.T, o *owners) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			t.Cleanup(func() { cancel(); <-done })
			lease := bridge.Lease{Identity: bridge.Identity{ProfileID: o.launch.Profile.ProfileID, OwnerID: o.launch.OwnerID, SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 1}, BackendGeneration: "generation-1", SlotOrdinal: 1, SlotGeneration: 1}
			var refused error
			go func() {
				defer close(done)
				_, refused = o.runtime.browser.Exchange(ctx, bridge.DisposeCommand{Lease: lease, DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())})
			}()
			deadline := time.Now().Add(5 * time.Second)
			for o.runtime.browser.State().Live == 0 {
				select {
				case <-done:
					t.Fatal("browser call refused", refused)
				default:
				}
				if time.Now().After(deadline) {
					t.Fatal("browser call never registered")
				}
				time.Sleep(time.Millisecond)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			// Composed here: an injected fault may also fail Close.
			launch := statefulLaunch(t, emptyProfileLaunch(t, seed))
			before := heldDescriptors()
			runtime, err := NewNativeRuntime(context.Background(), launch, "generation-1", BuildID)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = runtime.Close() })
			o := &owners{launch: launch, runtime: runtime, reader: newNativeCodexReadFixture(t), store: currentDeliveryStore(launch)}
			runtime.codexRead = o.reader.run.codexRead
			withDeliveryStore(t, runtime, o.store)
			journal := chatJournalBytes(t, launch)
			if row.fault != nil {
				row.fault(t, o)
			}
			opened := o.reader.opens.Load()
			out := retirementCall(t, runtime, "core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-1"})
			status, code := "unknown", "NATIVE_RETIREMENT_UNKNOWN"
			if row.failed == none {
				status, code = "ok", ""
			}
			if out.Status != status || out.Code != code {
				t.Errorf("answer %q %q", out.Status, out.Code)
			}
			ledger := viewMutations(runtime.mutations)
			ran := map[int]bool{}
			ran[2] = runtime.ingress.rootState().Retiring()
			_, admitted := runtime.historyAuthority.AdmitHistoryRead(context.Background())
			ran[3] = admitted != nil
			ran[4] = o.store.reads > 0
			ran[5] = ledger.fixture().State().Draining
			// A drained or frozen ledger refuses a parent by itself; without
			// those marks only the retired parent does.
			underLedgerGate(ledger, func() {
				state := ledger.fixture().State()
				state.Draining, state.Frozen, state.Retired = false, false, nil
			})
			ran[6] = !beginParent(ledger.selftest, "probe", func() {})
			finishParent(ledger.selftest, false)
			ran[8] = !bytes.Equal(journal, chatJournalBytes(t, launch))
			ran[9] = runtime.browser.State().Quiesced
			// The last step, the end of the document's waits, has no way to fail.
			ran[10] = documentQuiesced(t, runtime)
			if row.failed != 1 {
				_, _ = runtime.ReadSelectedCodex(context.Background(), thread.Request{})
				ran[1] = o.reader.opens.Load() == opened
			}
			for step, got := range ran {
				if step != row.failed && got != (step < row.failed) {
					t.Errorf("step %d ran: %v", step, got)
				}
			}
			if row.failed == none {
				requireHandoffNames(t, launch, 1, "")
				return
			}
			requireSpentRetirement(t, launch, runtime)
			_ = runtime.Close()
			if leaked := newDescriptors(before); len(leaked) != 0 {
				t.Errorf("descriptors left open %v", leaked)
			}
			requireNoSuccessor(t, launch)
		})
	}
}

func freshEmptyRecoveryFixtureUUID(t *testing.T) string {
	t.Helper()
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		t.Fatal(err)
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:])
}
