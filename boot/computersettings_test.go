package boot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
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

func (*settingsNativeFixture) Read(context.Context, port.ReadRequest) (*port.ReadResponse, error) {
	return nil, errors.New("unexpected read")
}
func (n *settingsNativeFixture) List(_ context.Context, request port.ListRequest) (*port.ListResponse, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &port.ListResponse{Binding: &port.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness}, Entries: []string{"note.md", "folder/"}}, nil
}

func (n *settingsNativeFixture) Inspect(_ context.Context, request port.ListRequest) (*port.DirectoryBinding, error) {
	n.calls++
	if n.after != nil {
		n.after()
	}
	return &port.DirectoryBinding{Root: request.Workspace.Root, ApprovedRoot: request.Workspace.ApprovedRoot, RelativePath: request.RelativePath, Physical: testWitness, ApprovedPhysical: testWitness, WritableByOthers: n.writable}, nil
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
	root := withClaims(&ComputerIngress{store: store, native: native, clock: clock, ownerID: "owner", computerID: "computer", peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, publication: &knownComputerPublication{receipt: publication, approval: a.Clone()}})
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
	if root.chat != nil || store.admits != 0 || len(root.tasks) != 0 || len(root.turns) != 0 || store.revision != 5 || root.readFacade != nil {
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
			out, err := root.settingsList(context.Background(), request)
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
					root.publication.receipt.PublishOperationId = "new"
				}
			}
			out, err := root.settingsList(context.Background(), request)
			if err == nil || out != nil || native.calls != 1 {
				t.Fatalf("late %s disclosed: %+v %v calls=%d", change, out, err, native.calls)
			}
		})
	}
}

func TestSettingsListRejectsWithdrawalBeforeIOAndMalformedWire(t *testing.T) {
	root, _, native, request := settingsFixture(t)
	_, _ = root.rootState().Withdraw()
	if out, err := root.settingsList(context.Background(), request); err == nil || out != nil || native.calls != 0 {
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
	root.publication.approval.ExpiresAt = store.approval.ExpiresAt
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
	type observed struct {
		raw []byte
		err error
	}
	ack := make(chan observed, 1)
	deactivation := requestFrame("withdraw-owner", "computer.authority.deactivate", "withdraw", map[string]any{})
	go func() {
		if err := ipc.WriteFrame(p.in, deactivation); err != nil {
			ack <- observed{err: err}
			return
		}
		raw, err := ipc.ReadFrame(p.out)
		ack <- observed{raw, err}
	}()
	select {
	case got := <-ack:
		var response wire.Response
		if got.err != nil || json.Unmarshal(got.raw, &response) != nil || response.Id == nil || *response.Id != wireTestID(3) || response.Result == nil || response.Result.Status != "ok" {
			t.Fatalf("withdrawal did not ACK while native waited: %s %v", got.raw, got.err)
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
	if root.chat != nil || store.admits != 0 || len(root.tasks) != 0 || len(root.turns) != 0 || store.revision != 5 || root.readFacade != nil {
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
			out, err := root.settingsInspect(context.Background(), wire.ComputerSettingsInspectRequest{Publication: request.Publication, WorkspaceId: request.WorkspaceId, RelativePath: request.RelativePath})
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
					root.publication.receipt.PublishOperationId = "new"
				}
			}
			out, err := root.settingsInspect(context.Background(), wire.ComputerSettingsInspectRequest{Publication: request.Publication, WorkspaceId: request.WorkspaceId, RelativePath: request.RelativePath})
			if err == nil || out != nil || native.calls != 1 {
				t.Fatalf("late %s disclosed: %+v %v calls=%d", change, out, err, native.calls)
			}
		})
	}
}

func TestSettingsInspectRejectsWithdrawalBeforeIOAndMalformedWire(t *testing.T) {
	root, _, native, request := settingsFixture(t)
	_, _ = root.rootState().Withdraw()
	if out, err := root.settingsInspect(context.Background(), wire.ComputerSettingsInspectRequest{Publication: request.Publication, WorkspaceId: request.WorkspaceId, RelativePath: request.RelativePath}); err == nil || out != nil || native.calls != 0 {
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
