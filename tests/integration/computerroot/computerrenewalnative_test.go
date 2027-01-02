//go:build darwin || linux

package computerroot_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/boot/container"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	policyclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/policy"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/tests/support/role"
	"github.com/legrch/farol/tests/support/temporary"
)

type renewalNativeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *renewalNativeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *renewalNativeClock) set(now time.Time) { c.mu.Lock(); c.now = now; c.mu.Unlock() }

// stoppedPollTimers gives the session a renewal ticker that never ticks: the
// slot's proactive poll is started and never polls, so only the requests of the
// test renew.
type stoppedPollTimers struct {
	systemclock.System
	polls atomic.Int32
}

func (s *stoppedPollTimers) Ticker(time.Duration) (<-chan time.Time, func()) {
	s.polls.Add(1)
	return nil, func() {}
}

// Real sole Store, journal, Darwin socket/IPC and native files; current consent
// is an explicit trusted-root fixture and time is modelled. No Electron, tunnel,
// actual ChatGPT caller, system-clock change or 72-hour live soak is claimed.
func TestNativeComputerRenewalSameSocketStoreSettingsAndRetainedMutation(t *testing.T) {
	role.Native(t)
	ctx := context.Background()
	base, err := os.MkdirTemp(temporary.Parent(), "farol-renewal-native-")
	if err != nil {
		t.Fatal(err)
	}
	baseInfo, err := os.Lstat(base)
	canonical, canonicalErr := filepath.EvalSymlinks(base)
	if err != nil || canonicalErr != nil || canonical != base || !baseInfo.IsDir() || baseInfo.Mode().Perm() != 0700 {
		t.Fatal("disposable root identity unavailable; retain", base)
	}
	var streamClosed, socketClosed, repositoryClosed, storeClosed bool
	// Registered first, so every original owner's cleanup must finish before
	// deletion. A failed test or unknown cleanup retains the fresh root as evidence.
	t.Cleanup(func() {
		if t.Failed() || !streamClosed || !socketClosed || !repositoryClosed || !storeClosed {
			t.Log("retained disposable renewal root", base)
			return
		}
		current, err := os.Lstat(base)
		canonical, canonicalErr := filepath.EvalSymlinks(base)
		if err != nil || canonicalErr != nil || canonical != base || !current.IsDir() || current.Mode().Perm() != 0700 || !os.SameFile(current, baseInfo) {
			t.Error("disposable root cleanup identity changed; retain", base)
			return
		}
		if err := os.RemoveAll(base); err != nil {
			t.Error("disposable root cleanup failed", err)
		}
	})
	// Each fresh allocation supplies a distinct namespace; no prior native roots,
	// host identities or operation IDs are selected by this fixture.
	id := func(name string) string { return name + "-" + filepath.Base(base) }
	profileID, ownerID, computerID, workspaceID := id("profile"), id("owner"), id("computer"), id("work")
	private := func(name string) string {
		p := filepath.Join(base, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	home := private("home")
	workspace := filepath.Join(home, "work")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	state := private("state")
	if err := os.Mkdir(filepath.Join(state, "mutations"), 0700); err != nil {
		t.Fatal(err)
	}
	// Keep controlled operation clocks behind real IPC deadlines at every step.
	// No production clock injection or selectable external test method is added.
	start := time.Now().Truncate(time.Millisecond).Add(-72 * time.Hour)
	clock := &renewalNativeClock{now: start}
	store, err := accessrepo.Create(state, accessrepo.Binding{
		ProfileID:  profileID,
		OwnerID:    ownerID,
		ComputerID: computerID,
	}, clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
			return
		}
		storeClosed = true
	})
	fileOwners, err := policyclient.New(home)
	if err != nil {
		t.Fatal(err)
	}
	root := withClaims(&ComputerIngress{
		store:  store,
		native: fileOwners,
		clock:  clock,
		peer: wire.Context{
			ProfileId:         profileID,
			BackendGeneration: id("backend"),
		},
		ownerID:    ownerID,
		computerID: computerID,
	})
	fence, err := root.Deactivate(ctx, id("withdraw-initial"))
	if err != nil {
		t.Fatal(err)
	}
	var ws, st unix.Stat_t
	if unix.Lstat(workspace, &ws) != nil || unix.Lstat(state, &st) != nil {
		t.Fatal("fixture physical identity unavailable")
	}
	approval := authority.Approval{
		OwnerID:    ownerID,
		ComputerID: computerID,
		Generation: 1,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: workspaceID,
			Root:        workspace,
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: fmt.Sprint(ws.Dev),
				Inode:  fmt.Sprint(ws.Ino),
			},
		}},
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Search, authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		FilePolicy:   authority.RootScopedFiles,
		ExpiresAt:    time.UnixMilli(start.Add(authority.TaskGrantLifetime).UnixMilli()).UTC(),
	}
	publication, err := root.Publish(ctx, id("original-owner-publication"), publishing{
		withdrawn:        *fence,
		SettingsRevision: "1",
		Approval:         approval,
		Renewable:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	j, err := grantcap.New(grantcap.Deps{
		Store:     accessrepo.NewPublication(func() accessrepo.Held { return store }),
		ProfileID: profileID,
		Clock:     clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	dial, err := container.DialConnector(nil)
	if err != nil {
		t.Fatal(err)
	}
	timers := &stoppedPollTimers{}
	s, err := composeTimedConnector(ctx, root, j, clock, timers, dial, store, store)
	if err != nil {
		t.Fatal(err)
	}
	journalRepo, err := mutationrepo.New(ctx, mutationrepo.Root{
		Path:     state,
		Device:   uint64(st.Dev),
		Inode:    uint64(st.Ino),
		OwnerUID: uint32(os.Geteuid()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := journalRepo.Close(); err != nil {
			t.Error(err)
			return
		}
		repositoryClosed = true
	})
	s.root.mutations, err = settingsMutations(root, computerMutationDependencies{
		Repository: journalRepo,
		Native:     fileOwners,
		Digester:   filesystemclient.Digester{},
	})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(id("disposable-renewal-launch")))
	launchHash := hex.EncodeToString(digest[:])
	opened, err := s.Open(ctx, id("original-connector-open"), wire.ComputerConnectorOpen{
		Publication:         *publication,
		RuntimeId:           id("same-runtime"),
		ConnectorGeneration: "4",
		LaunchDigest:        launchHash,
	})
	if err != nil {
		t.Fatal(err)
	}
	socketRoot := filepath.Dir(opened.Endpoint.SocketPath)
	rootInfo, e1 := os.Lstat(socketRoot)
	socketInfo, e2 := os.Lstat(opened.Endpoint.SocketPath)
	if e1 != nil || e2 != nil {
		t.Fatal("socket identity unavailable")
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
			return
		}
		if t.Failed() {
			return
		}
		a, e1 := os.Lstat(socketRoot)
		b, e2 := os.Lstat(opened.Endpoint.SocketPath)
		if e1 != nil || e2 != nil || !os.SameFile(a, rootInfo) || !os.SameFile(b, socketInfo) {
			t.Error("socket cleanup identity changed")
			return
		}
		if err := os.Remove(opened.Endpoint.SocketPath); err != nil {
			t.Error(err)
			return
		}
		if err := os.Remove(socketRoot); err != nil {
			t.Error(err)
			return
		}
		socketClosed = true
	})
	// Only the original slot's proactive poll was started, and no tick ever
	// reaches it; connector and host-guard lifetime stay live.
	if timers.polls.Load() != 1 {
		t.Fatal("original renewal poll unavailable")
	}
	stream, err := net.DialTimeout("unix", opened.Endpoint.SocketPath, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := stream.Close(); err != nil {
			t.Error(err)
			return
		}
		streamClosed = true
	})
	if stream.SetDeadline(time.Now().Add(20*time.Second)) != nil {
		t.Fatal("deadline unavailable")
	}
	writeNativeMutationJSON(t, stream, wire.ComputerConnectorHello{
		Binding: opened.Endpoint.Binding,
		Token:   opened.Endpoint.Token,
	})
	data, err := ipc.ReadFrame(stream)
	var ack wire.ComputerConnectorBinding
	if err != nil || json.Unmarshal(data, &ack) != nil || ack != opened.Endpoint.Binding {
		t.Fatal("same socket auth failed", err)
	}
	hello, _ := json.Marshal(wire.Handshake{
		ProtocolMajor: wire.ProtocolMajor,
		ProtocolMinor: wire.ProtocolMinor,
		BuildId:       opened.Endpoint.Binding.BuildId,
		ProfileId:     opened.Endpoint.Binding.ProfileId,
	})
	writeNativeMutationJSON(t, stream, wire.Request{
		Jsonrpc: "2.0",
		Id:      wireTestID(1),
		Method:  "core.handshake",
		Params:  wire.Call{Body: hello},
	})
	data, err = ipc.ReadFrame(stream)
	var response wire.Response
	if err != nil || json.Unmarshal(data, &response) != nil || response.Result == nil || response.Result.Status != "ok" {
		t.Fatal("same socket handshake failed", err)
	}
	p := &nativeMutationPeer{
		stream: stream,
		opened: *opened,
		next:   1,
	}
	e := opened.Execution
	observation := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	before := p.call(t, "computer.connector.verification", "", observation)
	var observedBefore wire.ComputerConnectorVerificationState
	if before.Status != "ok" || json.Unmarshal(before.Data, &observedBefore) != nil {
		t.Fatal("initial observation", before.Status, before.Code)
	}
	writeOperation := id("original-write-operation")
	write := wire.ComputerConnectorWrite{
		Execution:    e,
		CallId:       id("original-write"),
		WorkspaceId:  workspaceID,
		RelativePath: "sentinel.txt",
		Content:      "before renewal\n",
	}
	first := nativeMutationResult(t, p.call(t, "computer.workspace.write", writeOperation, write), "completed")
	originalApproval := root.known().Approval.Clone()
	for boundary, hours := range []int{12, 24, 72} {
		before, err := store.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		refreshes := root.known().RefreshCount
		// +1 ms past original expiry; later advances also pass the last renewed
		// expiry strictly, rather than relying on exact-boundary equality.
		at := start.Add(time.Duration(hours) * time.Hour).Add(time.Duration(boundary+1) * time.Millisecond)
		if !at.After(latestApproval(root.known()).ExpiresAt) {
			t.Fatal("modeled boundary has not expired")
		}
		fileBefore, err := os.Lstat(filepath.Join(workspace, "sentinel.txt"))
		if err != nil {
			t.Fatal(err)
		}
		contentBefore, err := os.ReadFile(filepath.Join(workspace, "sentinel.txt"))
		if err != nil {
			t.Fatal(err)
		}
		clock.set(at)
		// FIRST request after advancing time: neither File nor Settings nor a
		// proactive tick can renew authority before this retained observation.
		retained := nativeMutationResult(t, p.call(t, "computer.workspace.mutation.read", "", wire.ComputerConnectorMutationRead{
			Execution:    e,
			CallId:       id(fmt.Sprintf("observe-%d", hours)),
			OperationId:  writeOperation,
			WorkspaceId:  workspaceID,
			RelativePath: "sentinel.txt",
		}), "completed")
		// Capture physical evidence immediately after the observation, before any
		// subsequent Store/File/Settings operation. These are lower-bound guards
		// against an atomic same-content rewrite, independent of the old receipt.
		fileAfter, err := os.Lstat(filepath.Join(workspace, "sentinel.txt"))
		content, readErr := os.ReadFile(filepath.Join(workspace, "sentinel.txt"))
		expected := "before renewal\n"
		if hours != 12 {
			expected = "after renewal\n"
		}
		if err != nil || readErr != nil || !os.SameFile(fileBefore, fileAfter) || fileBefore.Size() != fileAfter.Size() ||
			!fileBefore.ModTime().Equal(fileAfter.ModTime()) || !bytes.Equal(contentBefore, content) || string(content) != expected {
			t.Fatal("retained observation repeated or changed the write", hours, err, readErr)
		}
		after, err := store.Status(ctx)
		if err != nil || after.Revision != before.Revision+1 || root.known().RefreshCount != refreshes+1 ||
			!latestApproval(root.known()).ExpiresAt.Equal(at.Add(authority.TaskGrantLifetime)) {
			t.Fatal("first observation did not renew exactly once", hours, err)
		}
		if !reflect.DeepEqual(retained.Origin, first.Origin) || !reflect.DeepEqual(retained.Receipt, first.Receipt) || retained.Publication != first.Publication {
			t.Fatal("original result changed")
		}
		current := connectorSlotHandle(t, s)
		if !reflect.DeepEqual(root.known().Approval, originalApproval) || root.receipt() != *publication ||
			connectorclient.BindingToWire(current.Binding()) != opened.Endpoint.Binding || connectorclient.ExecutionToWire(current.Execution()) != e {
			t.Fatal("renewal replaced original identities")
		}
		read := wire.ComputerReadRequest{
			OwnerId:       e.OwnerId,
			SessionId:     e.SessionId,
			TaskId:        e.TaskId,
			TaskEpoch:     e.TaskEpoch,
			ParticipantId: e.ParticipantId,
			TurnId:        e.TurnId,
			Generation:    e.Generation,
			CallId:        id(fmt.Sprintf("read-%d", hours)),
			WorkspaceId:   workspaceID,
			RelativePath:  "sentinel.txt",
		}
		if got := p.call(t, "computer.workspace.read", "", read); got.Status != "ok" {
			t.Fatal("read after modeled hours", hours, got.Status, got.Code)
		}
		if got, err := root.settingsReads().List(ctx, wire.ComputerSettingsListRequest{
			Publication:  *publication,
			WorkspaceId:  workspaceID,
			RelativePath: ".",
		}); err != nil || got == nil {
			t.Fatal("current Settings", hours, err)
		}
		if root.known().RefreshCount != refreshes+1 || !reflect.DeepEqual(root.known().Approval, originalApproval) ||
			root.receipt() != *publication || connectorclient.BindingToWire(connectorSlotHandle(t, s).Binding()) != opened.Endpoint.Binding {
			t.Fatal("subsequent reads renewed again or replaced original identities")
		}
		if hours == 12 {
			edit := wire.ComputerConnectorEdit{
				Execution:      e,
				CallId:         id("new-edit"),
				WorkspaceId:    workspaceID,
				RelativePath:   "sentinel.txt",
				ExpectedSHA256: first.Receipt.AfterSHA256,
				Edits: []wire.ComputerTextEdit{{
					OldText: "before",
					NewText: "after",
				}},
			}
			result := nativeMutationResult(t, p.call(t, "computer.workspace.edit", id("new-edit-operation"), edit), "completed")
			if result.Receipt.Replacements != 1 {
				t.Fatal("edit not applied once")
			}
		}
	}
	after := p.call(t, "computer.connector.verification", "", observation)
	var observed wire.ComputerConnectorVerificationState
	if after.Status != "ok" || json.Unmarshal(after.Data, &observed) != nil || !reflect.DeepEqual(observed, observedBefore) {
		t.Fatal("the observation changed", after.Status, after.Code)
	}
	if root.known().RefreshCount != 3 {
		t.Fatal("unexpected renewal count")
	}
	content, err := os.ReadFile(filepath.Join(workspace, "sentinel.txt"))
	if err != nil || string(content) != "after renewal\n" {
		t.Fatal("unexpected physical effects", err)
	}
	status, err := store.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Consent is withdrawn by publishing the next generation.
	withdrawn := latestApproval(root.known()).Clone()
	withdrawn.Generation++
	if err := store.UpdateApproval(ctx, repoport.ApprovalParams{
		Revision: status.Revision,
		Approval: withdrawn,
	}); err != nil {
		t.Fatal(err)
	}
	if got := p.call(t, "computer.connector.verification", "", observation); got.Status != "refused" || got.Code == nil || *got.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || len(got.Data) != 0 {
		t.Fatal("revoked consent did not produce known refusal; retain", got.Status, got.Code)
	}
}

// The hub type-asserts the launch publisher on its endpoint, so the real
// listener must keep that method when the hub holds it as a domain endpoint.
func TestNativeComputerConnectorOpenPublishesLaunchThroughTheWrappedListener(t *testing.T) {
	role.Native(t)
	s, _, _, _, in := newConnectorFixture(t)
	// Cleanup is registered as soon as the real listener exists, so a failed
	// Open still settles it and removes the owned root.
	dial, err := container.DialConnector(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Dial = func(ctx context.Context, b wire.ComputerConnectorBinding, m map[string]envelope.Method) (connectorEndpoint, error) {
		listener, err := dial(ctx, b, m)
		if err == nil {
			socket := listener.Endpoint().SocketPath
			root := filepath.Dir(socket)
			t.Cleanup(func() {
				if err := s.Shutdown(); err != nil {
					t.Errorf("connector settlement unknown; preserve the connector root: %v", err)
					return
				}
				for _, path := range []string{filepath.Join(root, "computer-go-launch.json"), socket, root} {
					if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
						t.Error("cannot remove an owned path; preserve the connector root")
						return
					}
				}
			})
		}
		return listener, err
	}
	lifecycle := "/private/tmp/lifecycle"
	in.LifecycleRoot = &lifecycle
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	opened, err := s.Open(ctx, "wrapped-listener-open", in)
	if err != nil || opened == nil || opened.LaunchFile == nil || opened.LaunchSha256 == nil {
		t.Fatal("Open with a lifecycle root did not publish its launch through the wrapped listener", err)
	}
	data, readErr := os.ReadFile(*opened.LaunchFile)
	sum := sha256.Sum256(data)
	if readErr != nil || hex.EncodeToString(sum[:]) != *opened.LaunchSha256 || filepath.Dir(*opened.LaunchFile) != filepath.Dir(opened.Endpoint.SocketPath) {
		t.Fatal("published launch file does not match the opened receipt")
	}
	var contract struct {
		Opened wire.ComputerConnectorOpened `json:"opened"`
	}
	if json.Unmarshal(data, &contract) != nil || contract.Opened.Endpoint != opened.Endpoint || contract.Opened.LaunchFile != nil {
		t.Fatal("published launch envelope crossed the opened endpoint")
	}
}
