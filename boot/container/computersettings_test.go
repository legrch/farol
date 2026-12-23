package container

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	settingssvc "github.com/legrch/farol/modules/computer/app/services/settings"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	policydesktop "github.com/legrch/farol/modules/computer/desktop/policy"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/document"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	settingsrepo "github.com/legrch/farol/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Real root/application/contract with controlled authority and native ports.
// No Chat service, participants, native filesystem or provider is constructed.
type settingsStoreFixture struct {
	*chatComputerStore
	after func()
}

func (s *settingsStoreFixture) WithOwnerApproval(ctx context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	err := inspect(accessrepo.Status{Revision: s.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
	if s.after != nil {
		s.after()
	}
	return err
}

type settingsNativeFixture struct {
	calls    int
	writable bool
	after    func()
}

func (*settingsNativeFixture) Read(context.Context, computerstore.ReadRequest) (*computerstore.ReadResponse, error) {
	return nil, errors.New("unexpected read")
}
func (n *settingsNativeFixture) List(_ context.Context, request computerstore.ListRequest) (*computerstore.ListResponse, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &computerstore.ListResponse{Binding: &computerstore.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness}, Entries: []string{"note.md", "folder/"}}, nil
}

// The inspection of a root also reads its Git layout; this folder has none.
func (n *settingsNativeFixture) GitMetadata(context.Context, port.Root, bool) (*computerstore.GitMetadata, error) {
	return nil, nil
}

func (n *settingsNativeFixture) Inspect(_ context.Context, request computerstore.ListRequest) (*computerstore.DirectoryBinding, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &computerstore.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness, WritableByOthers: n.writable}, nil
}

func settingsFixture(t *testing.T) (*ComputerIngress, *settingsStoreFixture, *settingsNativeFixture, wire.ComputerSettingsListRequest) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	a := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &settingsStoreFixture{chatComputerStore: &chatComputerStore{Repository: accessrepo.New(), approval: a.Clone(), clock: clock, revision: 4}}
	native := &settingsNativeFixture{}
	publication := wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}
	root := withKnown(withClaims(&ComputerIngress{store: store, native: native, clock: clock, ownerID: "owner", computerID: "computer", peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}}), publication, a.Clone())
	if _, err := root.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	return root, store, native, wire.ComputerSettingsListRequest{Publication: publication, WorkspaceId: "work", RelativePath: "."}
}

func TestSettingsListUsesPublishedOwnerWithoutChatAdmission(t *testing.T) {
	root, store, native, request := settingsFixture(t)
	// A real Chat admission may have advanced the same store before Settings.
	// Its existence is neither required nor fabricated by this owner call.
	store.revision++
	root.rootState().SetActive(true)
	body, _ := json.Marshal(request)
	out, err := root.Methods()["computer.settings.list"].Handle(context.Background(), desktop.Request{RequestID: "request", Body: body})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerSettingsListResponse", out.Data) != nil {
		t.Fatalf("owner list: %+v %v", out, err)
	}
	var result wire.ComputerSettingsListResponse
	if err := json.Unmarshal(out.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Publication != request.Publication || result.WorkspaceId != request.WorkspaceId || result.Root.Device != "1" || string(result.Entries) != `["note.md","folder/"]` || native.calls != 1 {
		t.Fatalf("crossed list: %+v, calls=%d", result, native.calls)
	}
	if root.reads().Chat() != nil || store.admits != 0 || root.consumed() != 0 || store.revision != 5 || root.reads().Shared() {
		t.Fatal("Settings fabricated Chat/Task membership or changed authority")
	}
}

func TestSettingsListRejectsCrossedPublicationBeforeIO(t *testing.T) {
	for _, field := range []string{"fence", "revision", "settings", "generation", "digest", "operation", "workspace"} {
		t.Run(field, func(t *testing.T) {
			root, _, native, request := settingsFixture(t)
			switch field {
			case "fence":
				request.Publication.Fence = "2"
			case "revision":
				request.Publication.StoreRevision = "5"
			case "settings":
				request.Publication.SettingsRevision = "9"
			case "generation":
				request.Publication.Generation = "4"
			case "digest":
				request.Publication.ApprovalDigest = strings.Repeat("b", 64)
			case "operation":
				request.Publication.PublishOperationId = "other"
			case "workspace":
				request.WorkspaceId = "outside"
			}
			out, err := root.settingsReads().List(context.Background(), request)
			if err == nil || out != nil || native.calls != 0 {
				t.Fatalf("crossed %s reached IO: %+v %v calls=%d", field, out, err, native.calls)
			}
		})
	}
}

func TestSettingsListRechecksOriginalOwnerAfterNativeIO(t *testing.T) {
	for _, change := range []string{"withdraw", "revision", "root", "exclusion", "owner", "computer", "expiry", "unknown", "publication"} {
		t.Run(change, func(t *testing.T) {
			root, store, native, request := settingsFixture(t)
			native.after = func() {
				switch change {
				case "withdraw":
					_, _ = root.rootState().Withdraw()
				case "revision":
					store.revision++
				case "root":
					store.approval.Workspaces[0].RootIdentity.Inode = "other"
				case "exclusion":
					store.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/disposable/note.md"}}
				case "owner":
					store.approval.OwnerID = "other"
				case "computer":
					store.approval.ComputerID = "other"
				case "expiry":
					store.approval.ExpiresAt = store.approval.ExpiresAt.Add(time.Minute)
				case "unknown":
					root.rootState().SetUnknown(true)
				case "publication":
					root.known().Publication.PublishOperationID = "new"
				}
			}
			out, err := root.settingsReads().List(context.Background(), request)
			if err == nil || out != nil || native.calls != 1 {
				t.Fatalf("late %s disclosed: %+v %v calls=%d", change, out, err, native.calls)
			}
		})
	}
}

func TestSettingsListRejectsWithdrawalBeforeIOAndMalformedWire(t *testing.T) {
	root, _, native, request := settingsFixture(t)
	_, _ = root.rootState().Withdraw()
	if out, err := root.settingsReads().List(context.Background(), request); err == nil || out != nil || native.calls != 0 {
		t.Fatal("withdrawn owner reached IO")
	}
	method := root.Methods()["computer.settings.list"]
	for _, body := range []string{`{}`, `{"publication":null}`, `{"workspaceId":"work","workspaceId":"other"}`} {
		out, err := method.Handle(context.Background(), desktop.Request{RequestID: "request", Body: json.RawMessage(body)})
		if err != nil || out == nil || out.Status != "refused" || native.calls != 0 {
			t.Fatalf("invalid boundary accepted: %+v %v", out, err)
		}
	}
}

func TestSettingsListWireWithdrawalWhileNativeWaits(t *testing.T) {
	root, store, native, request := settingsFixture(t)
	// This real Server fixture supplies a real cancellation deadline; align the
	// injected clock with it, rather than comparing it with a synthetic future.
	now := time.Now().Truncate(time.Millisecond)
	root.clock.(*computerClockFixture).now = now
	store.approval.ExpiresAt = now.Add(time.Hour)
	root.known().Approval.ExpiresAt = store.approval.ExpiresAt
	entered, release := make(chan struct{}), make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	native.after = func() { close(entered); <-release }
	p := taskWireTestConnectMethods(t, root.Methods(), root.peer)
	// Labels name the frames; each takes the connection's next sequence.
	requestFrame := func(_, method, operation string, body any) []byte {
		p.sequence++
		id := wireTestID(p.sequence)
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &p.scope, OperationId: taskWireOptional(operation), Body: raw}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := ipc.WriteFrame(p.in, requestFrame("held-settings", "computer.settings.list", "", request)); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Settings never reached native List")
	}
	// The writer withdraws in process, past the Settings read still in native.
	ack := make(chan error, 1)
	go func() {
		_, err := root.Deactivate(context.Background(), "withdraw-owner")
		ack <- err
	}()
	select {
	case err := <-ack:
		if err != nil {
			t.Fatal("withdrawal did not end while native waited", err)
		}
	case <-time.After(time.Second):
		t.Fatal("serial Settings handler blocked withdrawal")
	}
	close(release)
	raw, err := ipc.ReadFrame(p.out)
	var response wire.Response
	if err != nil || json.Unmarshal(raw, &response) != nil || response.Result == nil || response.Result.Status != "refused" || len(response.Result.Data) != 0 || native.calls != 1 {
		t.Fatalf("revoked native listing disclosed: %s %v", raw, err)
	}
}

func TestSettingsInspectUsesPublishedOwnerWithoutChatAdmission(t *testing.T) {
	root, store, native, request := settingsFixture(t)
	// A real Chat admission may have advanced the same store before Settings.
	// Its existence is neither required nor fabricated by this owner call.
	store.revision++
	root.rootState().SetActive(true)
	body, _ := json.Marshal(request)
	out, err := root.Methods()["computer.settings.inspect"].Handle(context.Background(), desktop.Request{RequestID: "request", Body: body})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerSettingsInspectResponse", out.Data) != nil {
		t.Fatalf("owner list: %+v %v", out, err)
	}
	var result wire.ComputerSettingsInspectResponse
	if err := json.Unmarshal(out.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Publication != request.Publication || result.WorkspaceId != request.WorkspaceId || result.Root.Device != "1" || native.calls != 1 {
		t.Fatalf("crossed list: %+v, calls=%d", result, native.calls)
	}
	if root.reads().Chat() != nil || store.admits != 0 || root.consumed() != 0 || store.revision != 5 || root.reads().Shared() {
		t.Fatal("Settings fabricated Chat/Task membership or changed authority")
	}
}

func TestSettingsInspectReportsWritableByOthersOnlyWhenTrue(t *testing.T) {
	for _, writable := range []bool{false, true} {
		root, _, native, request := settingsFixture(t)
		native.writable = writable
		root.rootState().SetActive(true)
		body, _ := json.Marshal(request)
		out, err := root.Methods()["computer.settings.inspect"].Handle(context.Background(), desktop.Request{RequestID: "request", Body: body})
		if err != nil || out == nil || out.Status != "ok" || wire.Validate("ComputerSettingsInspectResponse", out.Data) != nil {
			t.Fatalf("inspect: %+v %v", out, err)
		}
		var result wire.ComputerSettingsInspectResponse
		if err := json.Unmarshal(out.Data, &result); err != nil {
			t.Fatal(err)
		}
		if writable != (result.WritableByOthers != nil && *result.WritableByOthers) || (!writable && result.WritableByOthers != nil) || strings.Contains(string(out.Data), "writableByOthers") == !writable {
			t.Fatalf("writable=%v data=%s", writable, out.Data)
		}
	}
}

func TestSettingsInspectRejectsCrossedPublicationBeforeIO(t *testing.T) {
	for _, field := range []string{"fence", "revision", "settings", "generation", "digest", "operation", "workspace"} {
		t.Run(field, func(t *testing.T) {
			root, _, native, request := settingsFixture(t)
			switch field {
			case "fence":
				request.Publication.Fence = "2"
			case "revision":
				request.Publication.StoreRevision = "5"
			case "settings":
				request.Publication.SettingsRevision = "9"
			case "generation":
				request.Publication.Generation = "4"
			case "digest":
				request.Publication.ApprovalDigest = strings.Repeat("b", 64)
			case "operation":
				request.Publication.PublishOperationId = "other"
			case "workspace":
				request.WorkspaceId = "outside"
			}
			out, err := root.settingsReads().Inspect(context.Background(), wire.ComputerSettingsInspectRequest{Publication: request.Publication, WorkspaceId: request.WorkspaceId, RelativePath: request.RelativePath})
			if err == nil || out != nil || native.calls != 0 {
				t.Fatalf("crossed %s reached IO: %+v %v calls=%d", field, out, err, native.calls)
			}
		})
	}
}

func TestSettingsInspectRechecksOriginalOwnerAfterNativeIO(t *testing.T) {
	for _, change := range []string{"withdraw", "revision", "root", "exclusion", "owner", "computer", "expiry", "unknown", "publication"} {
		t.Run(change, func(t *testing.T) {
			root, store, native, request := settingsFixture(t)
			native.after = func() {
				switch change {
				case "withdraw":
					_, _ = root.rootState().Withdraw()
				case "revision":
					store.revision++
				case "root":
					store.approval.Workspaces[0].RootIdentity.Inode = "other"
				case "exclusion":
					store.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/disposable/note.md"}}
				case "owner":
					store.approval.OwnerID = "other"
				case "computer":
					store.approval.ComputerID = "other"
				case "expiry":
					store.approval.ExpiresAt = store.approval.ExpiresAt.Add(time.Minute)
				case "unknown":
					root.rootState().SetUnknown(true)
				case "publication":
					root.known().Publication.PublishOperationID = "new"
				}
			}
			out, err := root.settingsReads().Inspect(context.Background(), wire.ComputerSettingsInspectRequest{Publication: request.Publication, WorkspaceId: request.WorkspaceId, RelativePath: request.RelativePath})
			if err == nil || out != nil || native.calls != 1 {
				t.Fatalf("late %s disclosed: %+v %v calls=%d", change, out, err, native.calls)
			}
		})
	}
}

func TestSettingsInspectRejectsWithdrawalBeforeIOAndMalformedWire(t *testing.T) {
	root, _, native, request := settingsFixture(t)
	_, _ = root.rootState().Withdraw()
	if out, err := root.settingsReads().Inspect(context.Background(), wire.ComputerSettingsInspectRequest{Publication: request.Publication, WorkspaceId: request.WorkspaceId, RelativePath: request.RelativePath}); err == nil || out != nil || native.calls != 0 {
		t.Fatal("withdrawn owner reached IO")
	}
	method := root.Methods()["computer.settings.inspect"]
	for _, body := range []string{`{}`, `{"publication":null}`, `{"workspaceId":"work","workspaceId":"other"}`} {
		out, err := method.Handle(context.Background(), desktop.Request{RequestID: "request", Body: json.RawMessage(body)})
		if err != nil || out == nil || out.Status != "refused" || native.calls != 0 {
			t.Fatalf("invalid boundary accepted: %+v %v", out, err)
		}
	}
}

// P10b pin. A Settings authority read joins the root in one fixed order:
// the approval projection (read), the owner approval Store read, the root
// activation fence, the root state. With the root state lock held elsewhere
// it waits holding the projection and the fence; with the fence held
// elsewhere it waits holding the projection. Its callback runs with all
// three root locks held. The renewal currentness check without a connector
// takes the fence before the root state.
func TestSettingsAuthorityJoinsTheRootLocksInOrder(t *testing.T) {
	root, _, _, request := settingsFixture(t)
	ctx := context.Background()
	current, err := root.settingsAuthority(ctx, request.Publication)
	if err != nil {
		t.Fatal(err)
	}
	read := func() (<-chan [3]bool, <-chan error) {
		inside, done := make(chan [3]bool, 1), make(chan error, 1)
		go func() {
			done <- current.WithCurrent(ctx, func(*authority.Approval) error {
				inside <- [3]bool{readHeld(&root.approvalProjection), mutexHeld(&root.guard.mu), mutexHeld(&root.mu)}
				return nil
			})
		}()
		return inside, done
	}
	root.mu.Lock()
	inside, done := read()
	heldEventually(t, "the projection and the fence before the root state", func() bool {
		return readHeld(&root.approvalProjection) && mutexHeld(&root.guard.mu)
	})
	root.mu.Unlock()
	if err := <-done; err != nil || <-inside != [3]bool{true, true, true} {
		t.Fatal("Settings read under the joined locks", err)
	}
	root.guard.mu.Lock()
	inside, done = read()
	heldEventually(t, "the projection before the fence", func() bool { return readHeld(&root.approvalProjection) })
	root.guard.mu.Unlock()
	if err := <-done; err != nil || <-inside != [3]bool{true, true, true} {
		t.Fatal("Settings read under the joined locks", err)
	}
	root.mu.Lock()
	renewed := make(chan error, 1)
	go func() { renewed <- root.withRenewalCurrent(ctx, nil, func() error { return nil }) }()
	heldEventually(t, "the fence before the root state", func() bool { return mutexHeld(&root.guard.mu) })
	root.mu.Unlock()
	if err := <-renewed; err != nil {
		t.Fatal(err)
	}
}

// P10b pin. A Settings authority taken before the root became unknown
// refuses its next read, and no new one is issued; a withdrawal alone moves
// the fence, which refuses the held authority but still issues a new one for
// the same receipt.
func TestSettingsAuthorityRefusesAfterPoisonAndWithdrawal(t *testing.T) {
	ctx := context.Background()
	inspect := func(*authority.Approval) error { return nil }
	t.Run("withdrawal", func(t *testing.T) {
		root, _, _, request := settingsFixture(t)
		held, err := root.settingsAuthority(ctx, request.Publication)
		if err != nil || held.WithCurrent(ctx, inspect) != nil {
			t.Fatal("current Settings authority", err)
		}
		if _, err := root.rootState().Withdraw(); err != nil {
			t.Fatal(err)
		}
		if held.WithCurrent(ctx, inspect) == nil {
			t.Fatal("a withdrawn fence kept the Settings authority")
		}
		if fresh, err := root.settingsAuthority(ctx, request.Publication); err != nil || fresh == nil {
			t.Fatal("withdrawal refused issuing a Settings authority", err)
		}
	})
	t.Run("poison", func(t *testing.T) {
		root, _, _, request := settingsFixture(t)
		held, err := root.settingsAuthority(ctx, request.Publication)
		if err != nil {
			t.Fatal(err)
		}
		root.poison()
		if held.WithCurrent(ctx, inspect) == nil {
			t.Fatal("an unknown root kept the Settings authority")
		}
		if fresh, err := root.settingsAuthority(ctx, request.Publication); fresh != nil || err == nil {
			t.Fatal("an unknown root issued a Settings authority")
		}
	})
}

// leaseStoreFixture answers the owner approval read with exactly the status
// and approval a test scripts, and counts the reads.
type leaseStoreFixture struct {
	*settingsStoreFixture
	status   accessrepo.Status
	approval *authority.Approval
	entered  func()
	reads    int
}

func (s *leaseStoreFixture) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	s.reads++
	if s.entered != nil {
		s.entered()
	}
	return inspect(s.status, s.approval)
}

func leaseFixture(t *testing.T) (*ComputerIngress, *leaseStoreFixture, wire.ComputerSettingsListRequest) {
	t.Helper()
	root, store, _, request := settingsFixture(t)
	approval := store.approval.Clone()
	lease := &leaseStoreFixture{settingsStoreFixture: store, approval: &approval,
		status: accessrepo.Status{Revision: store.revision, Generation: approval.Generation, ApprovalPresent: true}}
	root.store = lease
	return root, lease, request
}

func settingsUnavailable(err error) bool {
	var failure *workspacect.Failure
	return errors.As(err, &failure) && *failure == workspacect.Failure{Code: "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", Source: "authority-store", Retry: "never"}
}

// P10d pin. The owner approval Store read is entered holding the approval
// projection for reading and neither the activation fence nor the root state.
func TestSettingsAuthorityEntersTheStoreBetweenProjectionAndFence(t *testing.T) {
	root, store, request := leaseFixture(t)
	current, err := root.settingsAuthority(context.Background(), request.Publication)
	if err != nil {
		t.Fatal(err)
	}
	var held [3]bool
	store.entered = func() {
		held = [3]bool{readHeld(&root.approvalProjection), mutexHeld(&root.guard.mu), mutexHeld(&root.mu)}
	}
	if err := current.WithCurrent(context.Background(), func(*authority.Approval) error { return nil }); err != nil || store.reads != 1 {
		t.Fatal(err, store.reads)
	}
	if held != [3]bool{true, false, false} || readHeld(&root.approvalProjection) {
		t.Fatalf("locks at the Store read: %v", held)
	}
}

// P10d pin. inspect works on its own copy of the approval, and its error is
// returned as it is.
func TestSettingsAuthorityGivesInspectACloneAndReturnsItsError(t *testing.T) {
	root, store, request := leaseFixture(t)
	current, err := root.settingsAuthority(context.Background(), request.Publication)
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused by inspect")
	if got := current.WithCurrent(context.Background(), func(a *authority.Approval) error {
		if a == store.approval {
			t.Fatal("inspect received the Store's approval")
		}
		a.Workspaces[0].Root, a.Capabilities[0] = "/changed", authority.Write
		return refused
	}); got != refused {
		t.Fatal("inspect error changed", got)
	}
	if store.approval.Workspaces[0].Root != "/disposable" || store.approval.Capabilities[0] != authority.List {
		t.Fatal("inspect changed the Store's approval", store.approval)
	}
}

// P10d pin. A lease accepts only acknowledged expiry-only renewals: the Store
// revision minus the refresh count is fixed at its first use.
func TestSettingsAuthorityAcceptsOnlyAcknowledgedExpiryRenewals(t *testing.T) {
	ctx := context.Background()
	inspect := func(*authority.Approval) error { return nil }
	root, store, request := leaseFixture(t)
	// An admission before the first use does not count against the lease.
	store.status.Revision += 2
	current, err := root.settingsAuthority(ctx, request.Publication)
	if err != nil || current.WithCurrent(ctx, inspect) != nil {
		t.Fatal("first use", err)
	}
	renew := func(revisions, refreshes uint64) {
		store.status.Revision += revisions
		root.known().RefreshCount += refreshes
		renewed := store.approval.Clone()
		renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Minute)
		store.approval = &renewed
		acknowledged := renewed.Clone()
		root.known().Current = &acknowledged
	}
	for range 2 {
		renew(1, 1)
		if err := current.WithCurrent(ctx, inspect); err != nil {
			t.Fatal("acknowledged renewal refused", err)
		}
	}
	for name, change := range map[string][2]uint64{"unacknowledged commit": {1, 0}, "refresh without commit": {0, 1}} {
		before, count := store.status.Revision, root.known().RefreshCount
		renew(change[0], change[1])
		if err := current.WithCurrent(ctx, inspect); !settingsUnavailable(err) {
			t.Fatal(name, "accepted", err)
		}
		store.status.Revision, root.known().RefreshCount = before, count
	}
	if err := current.WithCurrent(ctx, inspect); err != nil {
		t.Fatal("restored revision refused", err)
	}
}

// P10d pin. Each crossed fact alone refuses the read before inspect runs.
func TestSettingsAuthorityRefusesEachCrossedFact(t *testing.T) {
	changes := map[string]func(*ComputerIngress, *leaseStoreFixture){
		"unknown":        func(r *ComputerIngress, _ *leaseStoreFixture) { r.rootState().SetUnknown(true) },
		"exhausted":      func(r *ComputerIngress, _ *leaseStoreFixture) { r.rootState().SetExhausted(true) },
		"fence":          func(r *ComputerIngress, _ *leaseStoreFixture) { r.rootState().SetRevision(2) },
		"no record":      func(r *ComputerIngress, _ *leaseStoreFixture) { r.setKnown(nil) },
		"republished":    func(r *ComputerIngress, _ *leaseStoreFixture) { r.known().Publication.SettingsRevision = "9" },
		"absent":         func(_ *ComputerIngress, s *leaseStoreFixture) { s.status.ApprovalPresent = false },
		"behind publish": func(_ *ComputerIngress, s *leaseStoreFixture) { s.status.Revision = 3 },
		"nil approval":   func(_ *ComputerIngress, s *leaseStoreFixture) { s.approval = nil },
		"owner":          func(_ *ComputerIngress, s *leaseStoreFixture) { s.approval.OwnerID = "other" },
		"computer":       func(_ *ComputerIngress, s *leaseStoreFixture) { s.approval.ComputerID = "other" },
		"root owner":     func(r *ComputerIngress, _ *leaseStoreFixture) { r.ownerID = "other" },
		"root computer":  func(r *ComputerIngress, _ *leaseStoreFixture) { r.computerID = "other" },
		"generation":     func(_ *ComputerIngress, s *leaseStoreFixture) { s.status.Generation = 4 },
		"policy":         func(_ *ComputerIngress, s *leaseStoreFixture) { s.approval.Network = authority.ApprovedNetwork },
		"expiry": func(_ *ComputerIngress, s *leaseStoreFixture) {
			s.approval.ExpiresAt = s.approval.ExpiresAt.Add(time.Second)
		},
		"refresh overflow": func(r *ComputerIngress, _ *leaseStoreFixture) { r.known().RefreshCount = 5 },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			root, store, request := leaseFixture(t)
			current, err := root.settingsAuthority(context.Background(), request.Publication)
			if err != nil {
				t.Fatal(err)
			}
			change(root, store)
			inspected := false
			if err := current.WithCurrent(context.Background(), func(*authority.Approval) error { inspected = true; return nil }); !settingsUnavailable(err) || inspected {
				t.Fatal("accepted", err, inspected)
			}
		})
	}
	// A publication whose own fence or revision is not a positive number is
	// never read, whatever the root and the Store say.
	for name, change := range map[string]func(*wire.ComputerAuthorityPublication){
		"zero fence":    func(p *wire.ComputerAuthorityPublication) { p.Fence = "0" },
		"bad fence":     func(p *wire.ComputerAuthorityPublication) { p.Fence = "x" },
		"zero revision": func(p *wire.ComputerAuthorityPublication) { p.StoreRevision = "0" },
		"bad revision":  func(p *wire.ComputerAuthorityPublication) { p.StoreRevision = "x" },
	} {
		t.Run(name, func(t *testing.T) {
			root, store, request := leaseFixture(t)
			change(&request.Publication)
			withKnown(root, request.Publication, store.approval.Clone())
			if root.known().Publication.Fence == "0" {
				root.rootState().SetRevision(0)
			}
			current, err := root.settingsAuthority(context.Background(), request.Publication)
			if err != nil {
				t.Fatal(err)
			}
			if err := current.WithCurrent(context.Background(), func(*authority.Approval) error { t.Fatal("inspected"); return nil }); !settingsUnavailable(err) || store.reads != 0 {
				t.Fatal("accepted", err, store.reads)
			}
		})
	}
}

// P10d pin. A dead context or no inspection refuses before the Store read, a
// context that ends during the read refuses before inspect.
func TestSettingsAuthorityRefusesADeadContext(t *testing.T) {
	root, store, request := leaseFixture(t)
	current, err := root.settingsAuthority(context.Background(), request.Publication)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func(*authority.Approval) error { t.Fatal("inspected"); return nil }
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range []error{current.WithCurrent(nil, inspect), current.WithCurrent(ctx, inspect), current.WithCurrent(context.Background(), nil)} {
		if !settingsUnavailable(err) || store.reads != 0 {
			t.Fatal("dead call reached the Store", err, store.reads)
		}
	}
	ctx, cancel = context.WithCancel(context.Background())
	store.entered = cancel
	if err := current.WithCurrent(ctx, inspect); !settingsUnavailable(err) || store.reads != 1 {
		t.Fatal("ended context inspected", err)
	}
}

// P10d pin. No Settings authority is issued for a dead context, without a
// native workspace, for a Store without the owner approval read, without a
// record or for another receipt.
func TestSettingsAuthorityIssueRefusals(t *testing.T) {
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	for name, issue := range map[string]func(*ComputerIngress, *leaseStoreFixture, wire.ComputerAuthorityPublication) error{
		"nil context": func(r *ComputerIngress, _ *leaseStoreFixture, p wire.ComputerAuthorityPublication) error {
			_, err := r.settingsAuthority(nil, p)
			return err
		},
		"dead context": func(r *ComputerIngress, _ *leaseStoreFixture, p wire.ComputerAuthorityPublication) error {
			_, err := r.settingsAuthority(dead, p)
			return err
		},
		"no native": func(r *ComputerIngress, _ *leaseStoreFixture, p wire.ComputerAuthorityPublication) error {
			r.native = nil
			_, err := r.settingsAuthority(context.Background(), p)
			return err
		},
		"no owner read": func(r *ComputerIngress, s *leaseStoreFixture, p wire.ComputerAuthorityPublication) error {
			r.store = s.chatComputerStore
			_, err := r.settingsAuthority(context.Background(), p)
			return err
		},
		"no record": func(r *ComputerIngress, _ *leaseStoreFixture, p wire.ComputerAuthorityPublication) error {
			r.setKnown(nil)
			_, err := r.settingsAuthority(context.Background(), p)
			return err
		},
		"other receipt": func(r *ComputerIngress, _ *leaseStoreFixture, p wire.ComputerAuthorityPublication) error {
			p.ApprovalDigest = strings.Repeat("b", 64)
			_, err := r.settingsAuthority(context.Background(), p)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, store, request := leaseFixture(t)
			if err := issue(root, store, request.Publication); !settingsUnavailable(err) || store.reads != 0 {
				t.Fatal("issued", err, store.reads)
			}
		})
	}
}

// settingsScriptedNative answers each read with what a test scripts.
type settingsScriptedNative struct {
	settingsNativeFixture
	entries []string
	matches int
	size    int
}

func (n *settingsScriptedNative) List(ctx context.Context, r computerstore.ListRequest) (*computerstore.ListResponse, error) {
	out, err := n.settingsNativeFixture.List(ctx, r)
	out.Entries = n.entries
	return out, err
}
func (n *settingsScriptedNative) Search(_ context.Context, r computerstore.SearchRequest) (*computerstore.SearchResponse, error) {
	out := &computerstore.SearchResponse{Binding: &computerstore.DirectoryBinding{Root: r.Workspace.Root, RelativePath: r.RelativePath, ApprovedRoot: r.Workspace.ApprovedRoot}}
	for range n.matches {
		out.Matches = append(out.Matches, computerstore.SearchMatch{Path: "note.md", Line: 7, Text: "match", Truncated: true})
	}
	return out, nil
}
func (n *settingsScriptedNative) Read(context.Context, computerstore.ReadRequest) (*computerstore.ReadResponse, error) {
	text := strings.Repeat("a", n.size)
	digest := sha256.Sum256([]byte(text))
	return &computerstore.ReadResponse{Text: text, Bytes: uint64(n.size), SHA256: hex.EncodeToString(digest[:])}, nil
}

// settingsReadCall builds a fixture whose approval allows every read and calls
// one Settings read through its registered method.
func settingsRefused(out *desktop.Outcome, err error) bool {
	return err == nil && out != nil && out.Status == "refused" && out.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && out.Data == nil
}
func settingsReadCall(t *testing.T, native computerstore.Workspace) (*ComputerIngress, *leaseStoreFixture, func(context.Context, string) (*desktop.Outcome, error)) {
	t.Helper()
	root, store, request := leaseFixture(t)
	store.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Search}
	root.known().Approval = store.approval.Clone()
	root.native = native
	return root, store, func(ctx context.Context, read string) (*desktop.Outcome, error) {
		var in any = request
		switch read {
		case "search":
			in = wire.ComputerSettingsSearchRequest{Publication: request.Publication, WorkspaceId: "work", RelativePath: ".", Pattern: "match"}
		case "snapshot":
			in = wire.ComputerSettingsSnapshotRequest{Publication: request.Publication, WorkspaceId: "work", RelativePath: "note.md"}
		}
		body, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		return root.Methods()["computer.settings."+read].Handle(ctx, desktop.Request{RequestID: "read", Body: body})
	}
}

const settingsReadReceipt = `"publication":{"fence":"1","storeRevision":"4","settingsRevision":"8","generation":"3","approvalDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","publishOperationId":"publication"},"workspaceId":"work"`

// P10d pin. The four reads answer these exact bytes; an empty listing and no
// matches are empty arrays.
func TestSettingsReadsAnswerExactBytes(t *testing.T) {
	const root = `"root":{"path":"/disposable","device":"1","inode":"2"}`
	for _, c := range []struct {
		name, read string
		native     computerstore.Workspace
		want       string
	}{
		{"empty list", "list", &settingsScriptedNative{}, `,"relativePath":".",` + root + `,"entries":[],"truncated":false}`},
		{"inspect", "inspect", &settingsScriptedNative{}, `,"relativePath":".",` + root + `}`},
		{"no matches", "search", &settingsScriptedNative{}, `,"relativePath":".","pattern":"match",` + root + `,"matches":[],"resultLimited":false,"scanLimited":false}`},
		{"one match", "search", &settingsScriptedNative{matches: 1}, `,"relativePath":".","pattern":"match",` + root + `,"matches":[{"path":"note.md","line":"7","text":"match","truncated":true}],"resultLimited":false,"scanLimited":false}`},
		{"snapshot", "snapshot", &settingsScriptedNative{size: 3}, `,"relativePath":"note.md",` + root + `,"bytes":3,"sha256":"9834876dcfb05cb167a5c24953eba58c4ac89b1adf57f28f2f9d09af107ee8f0"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, call := settingsReadCall(t, c.native)
			out, err := call(context.Background(), c.read)
			if err != nil || out == nil || out.Status != "ok" || string(out.Data) != "{"+settingsReadReceipt+c.want {
				t.Fatalf("%+v %v %s", out, err, out.Data)
			}
		})
	}
}

// P10d pin. A refusal of the read itself keeps its code as a refused outcome;
// a missing native capability fails with its own code.
func TestSettingsReadsRefuseWithTheReadsOwnCode(t *testing.T) {
	for _, c := range []struct {
		name, read, code string
		native           computerstore.Workspace
	}{
		{"101 matches", "search", "WORKSPACE_HELPER_FAILED", &settingsScriptedNative{matches: 101}},
		{"over 262144 bytes", "snapshot", "WORKSPACE_HELPER_FAILED", &settingsScriptedNative{size: 262145}},
		{"no inspector", "inspect", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", &settingsSnapshotNative{}},
		{"no search", "search", "WORKSPACE_HELPER_FAILED", &settingsSnapshotNative{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, _, call := settingsReadCall(t, c.native)
			out, err := call(context.Background(), c.read)
			if err != nil || out == nil || out.Status != "refused" || out.Code != c.code || out.Data != nil {
				t.Fatalf("%+v %v", out, err)
			}
		})
	}
	for read, native := range map[string]computerstore.Workspace{"search": &settingsScriptedNative{matches: 100}, "snapshot": &settingsScriptedNative{size: 262144}} {
		_, _, call := settingsReadCall(t, native)
		if out, err := call(context.Background(), read); err != nil || out == nil || out.Status != "ok" {
			t.Fatal(read, "at its bound refused", out, err)
		}
	}
}

// P10d pin. A read refreshes the approval before it takes the authority. Only
// snapshot refreshes without a native workspace; no read refreshes on a dead
// context, and a refusal that claimed nothing is a refused outcome.
func TestSettingsReadsRefreshThenTakeTheAuthority(t *testing.T) {
	for _, read := range []string{"list", "inspect", "search", "snapshot"} {
		t.Run(read, func(t *testing.T) {
			// One read refreshes, then captures twice around its native call;
			// an inspection of the root captures once more before its Git read.
			reads := 3
			if read == "inspect" {
				reads = 4
			}
			_, store, call := settingsReadCall(t, &settingsScriptedNative{size: 3})
			if out, err := call(context.Background(), read); err != nil || out == nil || out.Status != "ok" || store.reads != reads {
				t.Fatal("reads", out, err, store.reads)
			}
			root, store, call := settingsReadCall(t, &settingsScriptedNative{size: 3})
			root.native = nil
			// Construction refuses a nil native workspace, so snapshot's
			// selection refusal here is not typed and stays unclassified.
			if out, err := call(context.Background(), read); read == "snapshot" {
				if out != nil || !settingsUnavailable(err) || store.reads != 1 {
					t.Fatal("without native", out, err, store.reads)
				}
			} else if !settingsRefused(out, err) || store.reads != 0 {
				t.Fatal("without native", out, err, store.reads)
			}
			dead, cancel := context.WithCancel(context.Background())
			cancel()
			_, store, call = settingsReadCall(t, &settingsScriptedNative{size: 3})
			if out, err := call(dead, read); !settingsRefused(out, err) || store.reads != 0 {
				t.Fatal("dead context", out, err, store.reads)
			}
			// A refused refresh ends the read before the authority.
			_, store, call = settingsReadCall(t, &settingsScriptedNative{size: 3})
			store.status.Generation = 9
			if out, err := call(context.Background(), read); !settingsRefused(out, err) || store.reads != 1 {
				t.Fatal("refused refresh", out, err, store.reads)
			}
		})
	}
}

// A read that starts just after a withdrawal claimed and wrote nothing, so the
// desktop must receive a refusal, not the unknown outcome that blocks it. A
// root that is already uncertain stays unknown.
func TestSettingsReadsAfterWithdrawalAreRefused(t *testing.T) {
	for _, read := range []string{"list", "inspect", "search", "snapshot"} {
		t.Run(read, func(t *testing.T) {
			root, store, native, request := settingsFixture(t)
			var in any = request
			switch read {
			case "search":
				in = wire.ComputerSettingsSearchRequest{Publication: request.Publication, WorkspaceId: "work", RelativePath: ".", Pattern: "match"}
			case "snapshot":
				in = wire.ComputerSettingsSnapshotRequest{Publication: request.Publication, WorkspaceId: "work", RelativePath: "note.md"}
			}
			body, _ := json.Marshal(in)
			method := root.Methods()["computer.settings."+read]
			call := desktop.Request{RequestID: "request", Body: body}
			_, _ = root.rootState().Withdraw()
			out, err := method.Handle(context.Background(), call)
			if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || out.Data != nil {
				t.Fatalf("withdrawn read: %+v %v", out, err)
			}
			root.rootState().SetUnknown(true)
			if out, err := method.Handle(context.Background(), call); err == nil || out != nil {
				t.Fatalf("uncertain root reported as known: %+v %v", out, err)
			}
			dead, cancel := context.WithCancel(context.Background())
			cancel()
			if out, err := method.Handle(dead, call); err == nil || out != nil {
				t.Fatalf("ended read of an uncertain root reported as known: %+v %v", out, err)
			}
			root.store = &renewalApprovalObservationFixture{renewalStoreFixture: &renewalStoreFixture{settingsStoreFixture: store},
				failure: authority.Fail("WORKSPACE_REQUEST_CANCELLED", "authority-store")}
			if out, err := method.Handle(context.Background(), call); err == nil || out != nil {
				t.Fatalf("classified failure made an uncertain root known: %+v %v", out, err)
			}
			if native.calls != 0 || store.revision != 4 {
				t.Fatal("refused read reached IO", native.calls, store.revision)
			}
		})
	}
}

// The routes are registered once. Each call reads the parts the root holds
// then, not the ones it held at registration.
func TestSettingsReadsUseThePartsHeldAtTheCall(t *testing.T) {
	root, _, registered, request := settingsFixture(t)
	root.rootState().SetActive(true)
	method := root.Methods()["computer.settings.list"]
	later := &settingsNativeFixture{}
	root.native = later
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), desktop.Request{RequestID: "request", Body: body})
	if err != nil || out == nil || out.Status != "ok" || registered.calls != 0 || later.calls != 1 {
		t.Fatal(out, err, registered.calls, later.calls)
	}
}

const (
	writtenComputer = "00000000-0000-4000-8000-000000000001"
	writtenFolder   = "00000000-0000-4000-8000-000000000002"
)

// unreadable is the real settings file with readings that a test makes fail.
type unreadable struct {
	*settingsrepo.File
	fail int
}

func (u *unreadable) Load() (*document.Object, error) {
	if u.fail > 0 {
		u.fail--
		return nil, errors.New("controlled read failure")
	}
	return u.File.Load()
}

// checkedDocument approves reading one verified folder.
func checkedDocument(t *testing.T) *document.Object {
	t.Helper()
	first, err := document.Default(writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(text string) any {
		value, err := document.Decode([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	build := strings.Repeat("c", 64)
	folder := decode(`{"workspaceId":"` + writtenFolder + `","root":"/a","label":"A","access":"read","excludedPaths":[],"rootIdentity":{"device":"1","inode":"2"},"accessCheck":{"buildId":"` + build +
		`","computerGeneration":1,"verifiedAt":"2026-10-04T09:00:00.000Z","rootIdentity":{"device":"1","inode":"2"}}}`)
	proof := decode(`{"profile":"readonly-computer/1","configRevision":1,"workspaceId":"` + writtenFolder +
		`","runtimeGeneration":"r","buildId":"` + build + `","protocol":"p","verifiedAt":"2026-10-04T09:00:00.000Z"}`)
	d, err := document.Parse(first.With("computer.workspaces", []any{folder}).With("setup.computer.configured", true).
		With("setup.computer.reachable", "reachable").With("setup.computer.verified", proof))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// writtenRoot is a private directory and a composed ingress of the computer the
// documents name, over a real access Store.
func writtenRoot(t *testing.T) (*ComputerIngress, *accessrepo.Store, func(string) string, *chatComputerFixture) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory := func(name string) string {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	store, err := accessrepo.Create(directory("computer"), accessrepo.Binding{ProfileID: "profile", OwnerID: "owner-desktop", ComputerID: writtenComputer}, accessrepo.Clock{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	chat := newChatComputerFixture(t)
	ingress, err := newComputerIngress(store, chat.service, &computerWorkspaceFixture{}, wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, "owner-desktop", writtenComputer)
	if err != nil {
		t.Fatal(err)
	}
	return ingress, store, directory, chat
}

// The composed writer's withdrawal lets the admission under way finish: while
// the effects gate is held, a publication of the settings leaves the fence
// where it is.
func TestStartedDocumentWithdrawalWaitsForTheAdmission(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	runtime := &nativeRuntime{}
	runtime.ingress, runtime.store = ingress, store
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	if err := runtime.startDocument(ctx, area, directory("state")); err != nil {
		t.Fatal(err)
	}
	publish := func(operation string) {
		out, err := runtime.document.Methods()["computer.settings.document.publish"].Handle(ctx, desktop.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out == nil || out.Status != "ok" || !strings.Contains(string(out.Data), `"status":"done"`) {
			t.Error("publication", out, err)
		}
	}
	publish("first-publication")
	fence := ingress.rootState().Revision()
	done := make(chan struct{})
	ingress.effects.Lock()
	go func() {
		defer close(done)
		publish("crossing-publication")
	}()
	select {
	case <-done:
		t.Error("published while the gate was held")
	case <-time.After(100 * time.Millisecond):
	}
	held := ingress.rootState().Revision()
	ingress.effects.Unlock()
	<-done
	if held != fence || ingress.rootState().Revision() == fence {
		t.Fatal("withdrawn across the admission", fence, held)
	}
}

// A narrowing is written and never read back. Until the file is read again no
// approval is published or shown as served and no chat read is admitted; after
// it the narrowed document is the one served. The file, the access Store, the
// publication owner and the wire methods are the composed ones; only the
// readings of the file fail.
func TestANarrowingNeverReadBackServesNothingOlder(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	opened, err := settingsrepo.Open(directory("state"))
	if err != nil {
		t.Fatal(err)
	}
	files := &unreadable{File: opened}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	tasks, models := taskReaders()
	writer := settingssvc.New(settingssvc.Dependencies{Documents: files, History: store, Tasks: tasks, Models: models, NewID: func() string { return writtenComputer }, Delivery: true, WithTimeout: context.WithTimeout})
	if out, err := writer.Initialize(ctx, settingssvc.InitializeCommand{}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	served := &policydesktop.Authority{Deactivate: ingress.publisher().DeactivateAfterAdmission, Publish: ingress.publisher().Approved, NewID: desktop.NewID, Now: time.Now}
	if out, err := writer.Attach(ctx, settingssvc.AttachCommand{Authority: served}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	owned := policydesktop.Document{Owner: writer, Claim: policydesktop.Lifetime()}
	methods := owned.Methods()
	// answer is one publication asked over the wire, window what the window is
	// shown after it.
	operations := 0
	publish := func() (status string) {
		operations++
		out, err := methods["computer.settings.document.publish"].Handle(ctx, desktop.Request{OperationID: fmt.Sprintf("publish-%d", operations), Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(out.Data, &answer); err != nil {
			t.Fatal(err)
		}
		return answer.Status
	}
	window := func() wire.SettingsDocumentState { return shownState(t, methods) }
	excluded := func() []string {
		var paths []string
		if err := store.WithOwnerApproval(ctx, func(_ accessrepo.Status, approval *authority.Approval) error {
			for _, e := range approval.ExcludedPaths {
				paths = append(paths, e.Path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return paths
	}
	reads := 0
	read := func(receipt wire.ComputerAuthorityPublication) error {
		reads++
		id := fmt.Sprint(reads)
		_, err := ingress.intentDesktop().Admit(ctx, "read-"+id, wire.ChatComputerAdmissionRequest{Publication: receipt, SessionId: "session-" + id, TaskId: "task-" + id, TurnId: "turn-" + id, WorkspaceIds: []string{writtenFolder}})
		return err
	}
	if publish() != "done" {
		t.Fatal("the approval before the narrowing was not published")
	}
	before := window()
	if before.Served != "granted" || before.Publication == nil || len(excluded()) != 0 {
		t.Fatal("served before the narrowing", before.Served, excluded())
	}

	// The narrowing: its write lands and both readings after it fail.
	files.fail = 2
	// It is an exclusion of a path, as the owner of the authority makes it.
	narrow, err := owned.Applied(wire.SettingsDocumentChange{Kind: "exclude", Now: "2026-10-04T09:00:00.000Z",
		Input: `{"workspaceId":"` + writtenFolder + `","excludedPaths":["/a/b"]}`})
	if err != nil {
		t.Fatal(err)
	}
	narrowed, err := narrow(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := opened.Load()
	if err != nil || narrowed.Status != capability.RecordUnknown || !strings.Contains(string(document.Compact(saved)), `"/a/b"`) {
		t.Fatal("the narrowing did not reach the file unread", narrowed.Status, narrowed.Code, err)
	}
	// The window is shown the document from before it, served by nothing.
	if shown := window(); strings.Contains(shownText(t, shown.Document), `"/a/b"`) || shown.Served != "none" || shown.Publication != nil {
		t.Fatal("shown after the narrowing", shown.Served)
	}

	// While the file cannot be read, nothing older comes back.
	for range 2 {
		files.fail = 1
		if status := publish(); status != "refused" {
			t.Fatal("publication over a file never read back", status)
		}
		state := window()
		if state.Served != "none" || state.Publication != nil {
			t.Fatal("older rights shown as served", state.Served, state.Publication)
		}
		if err := read(*before.Publication); err == nil || !strings.Contains(err.Error(), "COMPUTER_ADMISSION_REFUSED") {
			t.Fatal("chat read over the older publication", err)
		}
		if ingress.rootState().Active() {
			t.Fatal("an approval is active")
		}
	}

	// Once the file reads, the narrowed document is the one served.
	if publish() != "done" {
		t.Fatal("the narrowed document was not published")
	}
	after := window()
	if after.Served != "granted" || after.Publication == nil || after.Publication.ApprovalDigest == before.Publication.ApprovalDigest ||
		!slices.Equal(excluded(), []string{"/a/b"}) || !strings.Contains(shownText(t, after.Document), `"/a/b"`) {
		t.Fatal("served after the reading", after.Served, excluded())
	}
	if err := read(*after.Publication); err != nil {
		t.Fatal("chat read over the narrowed approval", err)
	}
}

// While the removal of a folder waits for the admission that claimed, nothing
// is served: a Settings read under way, a connector guard and a renewal are
// refused at once. The admission settles and is not unknown, and the next
// publication serves again. The writer, the file, the access Store and the
// publication owner are the composed ones.
func TestARemovedFolderEndsAReadUnderWayAtOnce(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, chat := writtenRoot(t)
	files, err := settingsrepo.Open(directory("state"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	tasks, models := taskReaders()
	writer := settingssvc.New(settingssvc.Dependencies{Documents: files, History: store, Tasks: tasks, Models: models, NewID: func() string { return writtenComputer }, Delivery: true, WithTimeout: context.WithTimeout})
	if out, err := writer.Initialize(ctx, settingssvc.InitializeCommand{}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	served := &policydesktop.Authority{Deactivate: ingress.publisher().DeactivateAfterAdmission, Publish: ingress.publisher().Approved, NewID: desktop.NewID, Now: time.Now}
	if out, err := writer.Attach(ctx, settingssvc.AttachCommand{Authority: served}); err != nil || out.Status != settingssvc.Done {
		t.Fatal(out, err)
	}
	owned := policydesktop.Document{Owner: writer, Claim: policydesktop.Lifetime()}
	methods := owned.Methods()
	ask := func(method, operation string, body []byte) wire.SettingsDocumentAnswer {
		out, err := methods["computer.settings.document."+method].Handle(ctx, desktop.Request{OperationID: operation, Body: body})
		var answer wire.SettingsDocumentAnswer
		if err != nil || out == nil || out.Status != "ok" || json.Unmarshal(out.Data, &answer) != nil {
			t.Error(method, out, err)
		}
		return answer
	}
	first := ask("publish", "first", []byte(`{}`)).State.Publication
	if first == nil {
		t.Fatal("nothing published")
	}
	// reader is one Settings read of a receipt: each call is a check it makes
	// while its native IO runs.
	reader := func(receipt wire.ComputerAuthorityPublication) func() error {
		held, err := ingress.root.Lease(ctx, publication.LeaseQuery{Publication: connectordesktop.PublicationFromWire(receipt)})
		if err != nil {
			t.Fatal(err)
		}
		return func() error {
			return held.Lease.WithCurrent(ctx, func(*authority.Approval) error { return nil })
		}
	}
	read := reader(*first)
	fence, err := strconv.ParseUint(first.Fence, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	host := repo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: 1}
	guard := publication.NewGuard(ingress.root, &sync.Mutex{}, ctx, host, connectordesktop.PublicationFromWire(*first), fence)
	connected := func() (current bool) {
		_ = guard.WithConnectorCurrent(ctx, host, func(ok bool) error { current = ok; return nil })
		return current
	}
	renewable := func() error { return ingress.withRenewalCurrent(ctx, nil, func() error { return nil }) }
	if err := read(); err != nil || !connected() || renewable() != nil {
		t.Fatal("served before the removal", err)
	}
	admit := func(turn string, receipt wire.ComputerAuthorityPublication) error {
		_, err := ingress.intentDesktop().Admit(ctx, "admit-"+turn, wire.ChatComputerAdmissionRequest{Publication: receipt, SessionId: "session-" + turn, TaskId: "task-" + turn, TurnId: turn, WorkspaceIds: []string{writtenFolder}})
		return err
	}

	// The admission has claimed and Chat is writing: the Store has no
	// participant yet.
	blocked, release := make(chan struct{}), make(chan struct{})
	chat.journal.hook = func() { close(blocked); <-release }
	admitted := make(chan error, 1)
	go func() { admitted <- admit("claimed", *first) }()
	<-blocked
	remove, err := owned.Applied(wire.SettingsDocumentChange{Kind: "remove", Now: "2026-10-04T09:00:00.000Z", Input: `{"workspaceId":"` + writtenFolder + `"}`})
	if err != nil {
		t.Fatal(err)
	}
	removed := make(chan capability.Recorded, 1)
	go func() {
		answer, err := remove(ctx)
		if err != nil {
			t.Error("the removal", err)
		}
		removed <- answer
	}()

	// Well inside the wait's bound of two seconds.
	for deadline := time.Now().Add(time.Second); read() == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("the read is served while the removal waits")
		}
	}
	if connected() || renewable() == nil {
		t.Error("a connector or a renewal is current beside the removal")
	}
	select {
	case answer := <-removed:
		t.Error("removed across the admission", answer.Status)
		removed <- answer
	default:
	}
	close(release)
	if err := <-admitted; err != nil {
		t.Fatal("the claimed admission", err)
	}
	answer := <-removed
	if answer.Status != capability.RecordDone || ingress.rootState().Unknown() {
		t.Fatal("after the admission", answer.Status, answer.Code)
	}
	if read() == nil || connected() {
		t.Error("served after the removal")
	}
	shown := shownState(t, methods)
	next := shown.Publication
	if next == nil {
		t.Fatal("nothing published after the removal", shown.Served)
	}
	if err := reader(*next)(); err != nil || renewable() != nil {
		t.Fatal("the next publication does not serve", err)
	}
}

// shownState is what the window is shown now.
func shownState(t *testing.T, methods map[string]desktop.Method) wire.SettingsDocumentState {
	t.Helper()
	body := fmt.Sprintf(`{"after":"0","deadlineMillis":"%d"}`, time.Now().Add(time.Second).UnixMilli())
	out, err := methods["computer.settings.document.next"].Handle(context.Background(), desktop.Request{Body: json.RawMessage(body)})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var state wire.SettingsDocumentState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

// shownText is the document of a state as the desktop reads it.
func shownText(t *testing.T, encoded *string) string {
	t.Helper()
	if encoded == nil {
		t.Fatal("no document is shown")
	}
	text, err := base64.StdEncoding.Strict().DecodeString(*encoded)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// An established profile whose document is gone is not a first run: nothing is
// written or published, at this start or the next.
func TestAnEstablishedProfileWithoutItsDocumentIsNotGivenADefault(t *testing.T) {
	ctx := context.Background()
	ingress, store, directory, _ := writtenRoot(t)
	state := directory("state")
	files, err := settingsrepo.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Save(checkedDocument(t), repo.DocumentFence{}); err != nil {
		t.Fatal(err)
	}
	area := &settingsArea{launch: NativeLaunch{ComputerID: writtenComputer, SettingsMutations: true}, stores: &storageArea{buildID: strings.Repeat("c", 64)}}
	start := func() *nativeRuntime {
		t.Helper()
		runtime := &nativeRuntime{}
		runtime.ingress, runtime.store = ingress, store
		if err := runtime.startDocument(ctx, area, state); err != nil {
			t.Fatal(err)
		}
		return runtime
	}
	call := func(runtime *nativeRuntime, operation string) wire.SettingsDocumentAnswer {
		t.Helper()
		out, err := runtime.document.Methods()["computer.settings.document.publish"].Handle(ctx, desktop.Request{OperationID: operation, Body: json.RawMessage(`{}`)})
		if err != nil || out.Status != "ok" {
			t.Fatal(out, err)
		}
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(out.Data, &answer); err != nil {
			t.Fatal(err)
		}
		return answer
	}
	if answer := call(start(), "publish-established"); answer.Status != "done" {
		t.Fatal(answer.Status, answer.Code)
	}
	before, err := store.Status(ctx)
	if err != nil || before.Generation == 0 {
		t.Fatal("no approval was published", before, err)
	}
	saved := filepath.Join(state, "config.json")
	if err := os.Remove(saved); err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"publish-lost", "publish-lost-again"} {
		answer := call(start(), operation)
		if answer.Status == "done" || answer.State.Document != nil || answer.State.Error == nil || *answer.State.Error != "SETTINGS_READ_FAILED" {
			t.Fatal("served over a lost document", answer.Status)
		}
		if _, err := os.Lstat(saved); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a default was written", err)
		}
		if after, err := store.Status(ctx); err != nil || after != before {
			t.Fatal("the store moved", before, after, err)
		}
	}
}
