package container

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	chatretirement "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	custodyowner "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	deliverydomain "github.com/legrch/farol/apps/engine/modules/computer/domain/delivery"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	taskcapability "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

// keptOnce requires a getter to build its component once and hand the same one
// out again.
func keptOnce[T comparable](t *testing.T, name string, get func() (T, error)) T {
	t.Helper()
	first, err := get()
	second, again := get()
	var absent T
	if err != nil || again != nil || first == absent || first != second {
		t.Errorf("%s: %v %v %v %v", name, first, second, err, again)
	}
	return first
}

// Every getter of serve's areas builds its component once. The owners under
// them are empty ones: a getter only wires, so it opens none of them.
func TestServeAreaGettersKeepOneComponent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	launch := NativeLaunch{OwnerID: "owner", ComputerID: "computer"}
	owned := &container{profile: &profile.Qualified{}, chats: chatOwners{lifecycle: &chatlifecycle.Capability{}}, computers: computerOwners{store: &accessrepo.Store{}, mutationStore: &mutationrepo.Repository{}}}
	stores := &storageArea{launch: launch, owned: owned}
	chats := &chatArea{lifetime: ctx, launch: launch, scope: journal.Scope{ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration}, peer: peer, stores: stores, owned: owned}
	computers := &computerArea{lifetime: ctx, buildID: "build", launch: launch, peer: peer, stores: stores, owned: owned, files: &filesystem.Policies{}}
	settings := &settingsArea{lifetime: ctx, launch: launch, peer: peer, stores: stores, computers: computers, owned: owned}
	tasks := &taskArea{lifetime: ctx, owned: owned, read: tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir()}}

	keptOnce(t, "session", func() (*chatsession.Service, error) { return chats.session(), nil })
	keptOnce(t, "retirement", func() (*chatretirement.Service, error) { return chats.retirement(), nil })
	keptOnce(t, "exchange", chats.exchange)
	keptOnce(t, "browser", chats.physical)
	owned.chat().conversations = keptOnce(t, "conversations", chats.conversations)
	owned.computer().ingress = keptOnce(t, "ingress", computers.ingress)
	keptOnce(t, "connector journal", computers.journal)
	owned.computer().connector = keptOnce(t, "connector", computers.connector)
	keptOnce(t, "stop owner", func() (*stop.Capability, error) { return computers.stopOwner(), nil })
	facts, slot := newAdmissions()
	run := &container{buildID: "build"}
	run.computer().ingress, run.computer().store, run.computer().connector = owned.computer().ingress, owned.computer().store, owned.computer().connector
	run.computer().desktopFacts, run.computer().slot = facts, slot
	run.computer().tunnel, run.computer().desktopTunnel = Tunnel()
	run.computer().custody = new(custodyowner.Capability)
	area := newAuthority(run, t.TempDir(), t.TempDir(), new(settingscap.Capability))
	area.compose()
	owned.computer().mutations = keptOnce(t, "mutations", settings.mutations)
	keptOnce(t, "task lifetime", func() (taskcapability.Lifetime, error) { return tasks.sharedLifetime(), nil })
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
	"fresh claim":      "apps/engine/modules/chat/infra/repos/fresh.Start",
	"handoff store":    "apps/engine/modules/chat/infra/repos/handoff.New",
	"handoff open":     "apps/engine/modules/chat/app/capabilities/handoff.(*Capability).Open",
	"journal":          "apps/engine/modules/chat/infra/repos/lifecycle.New",
	"results":          "apps/engine/modules/chat/infra/repos/result.NewNative",
	"chat lifecycle":   "apps/engine/modules/chat/app/capabilities/lifecycle.New",
	"mutation store":   "apps/engine/modules/computer/infra/repos/mutation.New",
	"mutation history": "apps/engine/modules/computer/infra/repos/mutation.(*Repository).FreshHistory",
	// Only a retirement replaces a journal; no start reaches it.
	"journal replacement": "apps/engine/modules/chat/infra/repos/lifecycle.(*disk).replace",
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
		// The edit delivery is composed at the end of the Settings step, after this check.
		"settings-recheck":            {settings: true, at: "mutation store", damage: damageRoots, want: "PROFILE_ROOT_REFUSED"},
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
			state := &container{buildID: BuildID, profile: qualified, lifetime: desktoplifetime.NewLifetime(probe), computers: computerOwners{connector: &Connector{}}}
			if err := state.start(probe, launch, "generation-1"); err == nil || err.Error() != row.want {
				t.Errorf("failure %v", err)
			}
			got := recorded{delivery: state.computer().settingsDelivery != nil, connected: state.computer().ingress.mutations != nil, history: state.chat().history != nil, read: state.task().handoff != nil}
			if got != row.recorded || (state.chat().historyAuthority != nil) != got.history || (state.chat().retiredArchive != nil) != got.history {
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

// Native journal/filesystem and real Go delivery policy, with an explicit
// Settings-store/consent fixture. Separate OS-process framing is tested by the
// read-only CLI journey; this does not claim real Electron/MCP/Shell acceptance.
func TestFreshSessionWritableReopenRetainsOriginalUnknown(t *testing.T) {
	testFreshSessionWritableReopen(t, false)
}

func TestFreshSessionWriteReservationWithoutTerminalKeepsWritableReopenAndHistory(t *testing.T) {
	testFreshSessionWritableReopen(t, true)
}

func testFreshSessionWritableReopen(t *testing.T, interruptedProcess bool) {
	t.Helper()
	launch, workspace, _ := recoveryNativeFixture(t)
	if interruptedProcess {
		// Canonical reservation in actual private storage, without spawning a
		// process or inventing an exit/cleanup receipt for the old operation.
		computer := filepath.Join(launch.Profile.Root, "computer")
		var root unix.Stat_t
		if err := unix.Lstat(computer, &root); err != nil {
			t.Fatal(err)
		}
		journal, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: computer, Device: uint64(root.Dev), Inode: root.Ino, OwnerUID: root.Uid})
		if err != nil {
			t.Fatal(err)
		}
		defer journal.Close()
		scope := processdomain.ConnectorScope{Host: connector.Host{ProfileID: launch.Profile.ProfileID, BackendGeneration: "old-backend", BuildID: "old-build", RuntimeID: "old-runtime", LaunchDigest: strings.Repeat("b", 64), ConnectorGeneration: 1}, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, CallID: "old-call", ComputerGeneration: 1, Generation: 1}
		reservation, err := journal.ConnectorProcessReservation(scope)
		if err != nil {
			t.Fatal(err)
		}
		intent := processdomain.Intent{OperationID: "interrupted-shell-write", Binding: authority.Binding{Identity: authority.Identity{OwnerID: launch.OwnerID, SessionID: "old-session", TaskID: "old-task", TaskEpoch: 1}, ParticipantID: "old-participant", TurnID: "old-turn"}, Seal: processdomain.Seal{Write: true, Digest: strings.Repeat("a", 64), WorkspaceID: "old-workspace", Root: workspace, Cwd: workspace, RootIdentity: authority.RootIdentity{Device: "12", Inode: "34"}}, Deadline: time.Unix(1900000000, 0)}
		receipt, err := reservation.Reserve(context.Background(), intent)
		if err != nil || receipt == nil || receipt.Status != repo.Reserved {
			t.Fatal("old write reservation missing", err)
		}
		if err := journal.Close(); err != nil {
			t.Fatal(err)
		}
	}
	before := recoverySnapshot(t, launch.Profile.Root)
	launch.StartupMode, launch.SettingsMutations = "fresh", true
	for n := 0; n < 2; n++ {
		r, err := composed(launch, fmt.Sprintf("fresh-writable-%d", n))
		if err != nil {
			t.Fatal(err)
		}
		if r.chat().retirement != nil || r.computer().mutations == nil {
			t.Fatal("fresh native mutation composition unavailable")
		}
		methods, err := r.Methods()
		if err != nil {
			t.Fatal(err)
		}
		status, err := methods["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: json.RawMessage(`{}`)})
		var observed wire.CoreFreshStatus
		if err != nil || status == nil || status.Status != "ok" || json.Unmarshal(status.Data, &observed) != nil || observed.InterruptedCommand != interruptedProcess {
			t.Fatal("fresh history observation missing or promoted to cleanup", status, err)
		}
		generation := n + 2
		withDeliveryStore(t, r, &deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: deliverydomain.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: uint64(generation)}}})
		publication := nativeSettingsPublication(t, r, workspace, generation)
		name := fmt.Sprintf("new-canary-%d.txt", n)
		if err := os.WriteFile(filepath.Join(workspace, name), []byte("before"), 0600); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte("before"))
		request := wire.ComputerSettingsEditRequest{Publication: publication, WorkspaceId: "00000000-0000-4000-8000-000000000004", RelativePath: name, ExpectedSHA256: hex.EncodeToString(hash[:]), Edits: []wire.ComputerTextEdit{{OldText: "before", NewText: "after"}}}
		owner := deliveryRoot{owner: r.computer().settingsDelivery}
		out, err := owner.apply(context.Background(), fmt.Sprintf("00000000-0000-4000-8000-%012d", n+1000), request)
		if err != nil || !offered(out) || out.Phase != "completed" || out.Retention != "durable" {
			t.Fatalf("fresh real mutation receipt unavailable: %+v %v", out, err)
		}
		data, err := os.ReadFile(filepath.Join(workspace, name))
		if err != nil || string(data) != "after" {
			t.Fatal("new file edit did not execute exactly once", err)
		}
		if err := owner.acknowledge(context.Background(), out.Receipt.ID, out.Receipt.Pending); err != nil {
			t.Fatal("current delivery ACK unconfirmed", err)
		}
		closed := nativeSettingsCall(t, r, "core.fresh.close", "close-current", wire.CoreFreshClose{})
		if closed.Status != "ok" || r.Close() != nil {
			t.Fatal("current fresh drain failed", closed)
		}
		after := recoverySnapshot(t, launch.Profile.Root)
		for key, original := range before {
			// New canary publication intentionally changes this directory's
			// version. Every pre-existing file and journal stays exact.
			if key == "/workspace" {
				continue
			}
			if after[key] != original {
				t.Fatal("fresh write/reopen changed original UNKNOWN or history", key)
			}
		}
	}
}

// documentNext is one host wait for a settings state later than any.
func documentNext(ctx context.Context, r *container, wait time.Duration) (*envelope.Outcome, error) {
	body := json.RawMessage(fmt.Sprintf(`{"after":"18446744073709551615","deadlineMillis":"%d"}`, time.Now().Add(wait).UnixMilli()))
	methods, err := invocation.Open(bind.Settings(r.computer().settings, r.computer().settingsClaim))
	if err != nil {
		return nil, err
	}
	return methods["computer.settings.document.next"].Handle(ctx, envelope.Request{Body: body})
}

func TestFreshSessionRefusesIndependentChatOwnerAndLostClaim(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	claim := filepath.Join(launch.Profile.Root, "chat", "chat-lifecycle.claim")
	fd, err := os.Open(claim)
	if err != nil {
		t.Fatal(err)
	}
	if err = unix.Flock(int(fd.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	launch.StartupMode = "fresh"
	if r, err := composed(launch, "busy-chat"); r != nil || err == nil {
		if r != nil {
			_ = r.Close()
		}
		t.Fatal("old Chat owner admitted")
	}
	if err = fd.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := composed(launch, "new-chat")
	if err != nil {
		t.Fatal(err)
	}
	// The connector offers a member mutation and process methods from these two.
	if r.chat().retirement != nil || r.computer().mutations != nil || r.computer().ingress.processes != nil {
		t.Fatal("fresh run without settings mutations gained mutation or process authority")
	}
	original := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
	if err = os.Rename(original, original+".retained"); err != nil {
		t.Fatal(err)
	}
	if err = r.fresh.Verify(); err == nil {
		t.Fatal("lost current claim accepted")
	}
	methods, _ := r.Methods()
	out, err := methods["core.fresh.close"].Handle(context.Background(), envelope.Request{OperationID: "close-lost", Body: []byte(`{}`)})
	if err != nil || out.Status != "unknown" {
		t.Fatal(out, err)
	}
	// The method guard and the drain each verify the claim on their own.
	status, err := methods["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	if err != nil || status.Status != "unknown" || status.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("lost claim still served", status, err)
	}
	drain, err := freshSessionMethods(t, r)["core.fresh.close"].Handle(context.Background(), envelope.Request{OperationID: "drain-lost", Body: []byte(`{}`)})
	if err != nil || drain.Status != "unknown" || drain.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("lost claim drained", drain, err)
	}
	if err = r.Close(); err == nil {
		t.Fatal("lost claim close reported clean")
	}
}

// claimDroppingStore loses the session claim while the drain reads Settings.
type claimDroppingStore struct {
	*deliveryStoreFixture
	drop func()
}

func (s claimDroppingStore) Load(ctx context.Context) (deliverydomain.Snapshot, error) {
	s.drop()
	return s.deliveryStoreFixture.Load(ctx)
}

// A claim lost while the drain ran leaves the drain unconfirmed: the claim is
// verified again after the last step, not only before the first.
func TestFreshSessionClaimLostDuringDrainIsNotReportedDrained(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	launch.StartupMode, launch.SettingsMutations = "fresh", true
	r, err := composed(launch, "fresh-dropped-claim")
	if err != nil {
		t.Fatal(err)
	}
	claim := filepath.Join(launch.Profile.Root, "chat", "fresh-session.claim")
	dropped := false
	withDeliveryStore(t, r, claimDroppingStore{&deliveryStoreFixture{value: deliverydomain.Snapshot{Revision: 1, Current: deliverydomain.Identity{ProfileID: launch.Profile.ProfileID, OwnerID: launch.OwnerID, ComputerID: launch.ComputerID, Generation: 2}}}, func() {
		if !dropped {
			dropped = true
			if err := os.Rename(claim, claim+".retained"); err != nil {
				t.Error(err)
			}
		}
	}})
	// The drain itself, without the method guard that verifies the claim too.
	out, err := freshSessionMethods(t, r)["core.fresh.close"].Handle(context.Background(), envelope.Request{OperationID: "drain-dropped", Body: []byte(`{}`)})
	if err != nil || !dropped || out.Status != "unknown" || out.Code != "FRESH_SESSION_DRAIN_UNCONFIRMED" {
		t.Fatal("dropped claim reported drained", dropped, out, err)
	}
	if !r.chat().browser.State().Quiesced {
		t.Fatal("the drain did not reach its last step")
	}
	if err := r.Close(); err == nil {
		t.Fatal("lost claim close reported clean")
	}
}

// The guarded routes of a fresh session refuse as soon as Close starts, while
// the session still holds its claim.
func TestFreshSessionRoutesRefuseFromTheStartOfClose(t *testing.T) {
	launch, _, _ := recoveryNativeFixture(t)
	launch.StartupMode = "fresh"
	r, err := composed(launch, "fresh-closing")
	if err != nil {
		t.Fatal(err)
	}
	methods, err := r.Methods()
	if err != nil {
		t.Fatal(err)
	}
	status := func() *envelope.Outcome {
		t.Helper()
		out, err := methods["core.fresh.status"].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
		if err != nil || out == nil {
			t.Fatal(out, err)
		}
		return out
	}
	if out := status(); out.Status != "ok" {
		t.Fatal("open session refused its status", out)
	}
	// The connector's session admission holds Close at the connector's shutdown,
	// which comes before the claim is released. An Open holds that admission
	// while the root's claim of its operation waits here, and then is refused.
	entered, proceed := make(chan struct{}), make(chan struct{})
	r.computer().connector.claims = func(string) error {
		close(entered)
		<-proceed
		return errors.New("fixture refuses the operation")
	}
	refused := make(chan error, 1)
	go func() {
		_, err := r.computer().connector.Service.Open(context.Background(), connector.OpenCommand{OperationID: "held"})
		refused <- err
	}()
	select {
	case <-entered:
	case err := <-refused:
		t.Fatal("Open did not reach its claim", err)
	}
	release := sync.OnceFunc(func() {
		close(proceed)
		if err := <-refused; err == nil {
			t.Error("the holding Open succeeded")
		}
	})
	defer release()
	closed := make(chan error, 1)
	go func() { closed <- r.Close() }()
	deadline := time.Now().Add(5 * time.Second)
	for status().Status == "ok" {
		if time.Now().After(deadline) {
			t.Fatal("close did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if err := r.fresh.Verify(); err != nil {
		t.Fatal("claim released before the connector shut down", err)
	}
	if out := status(); out.Status != "unknown" || out.Code != "FRESH_SESSION_CLAIM_UNCONFIRMED" {
		t.Fatal("closing session still served", out)
	}
	release()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}

// freshSessionMethods are the methods of the session alone, without the guard.
func freshSessionMethods(t *testing.T, r *container) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(bind.Session(r.fresh != nil, r.chat().session))
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// composed is NewNativeRuntime over a tunnel of its own.
func composed(launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) (*container, error) {
	client, desktop := Tunnel()
	return NewNativeRuntime(context.Background(), launch, generation, BuildID, client, desktop)
}
