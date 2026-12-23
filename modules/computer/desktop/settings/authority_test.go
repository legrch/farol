package settings

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	publicationsvc "github.com/legrch/farol/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// Both publication methods refuse before either root effect, and a valid
// request reaches it once with the caller's operation.
func TestAuthorityRefusesBeforeAnyRootEffect(t *testing.T) {
	var reached []string
	methods := Authority{OwnerID: "owner", ComputerID: "computer",
		Deactivate: func(_ context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
			reached = append(reached, "deactivate "+operation)
			return &wire.ComputerAuthorityDeactivateResponse{Fence: "1", StoreRevision: "1"}, nil
		},
		Publish: func(_ context.Context, operation string, _ wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
			reached = append(reached, "publish "+operation)
			return nil, context.Canceled
		}}.Methods()
	publish := func(approval string) []byte {
		raw, err := json.Marshal(wire.ComputerAuthorityPublishRequest{Fence: "1", ExpectedStoreRevision: "1", SettingsRevision: "1", Approval: json.RawMessage(approval)})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for name, method := range methods {
		for _, request := range []desktop.Request{{OperationID: "operation", Body: []byte("{")}, {Body: []byte("{}")}, {OperationID: "operation", Body: publish(`{}`)}} {
			out, err := method.Handle(context.Background(), request)
			if err != nil || method.Concurrent || out.Status != "refused" || out.Code != "invalid_ingress_request" {
				t.Fatal(name, out, err)
			}
		}
	}
	if len(methods) != 2 || len(reached) != 0 {
		t.Fatal("refused request reached the root", reached)
	}
	out, err := methods["computer.authority.deactivate"].Handle(context.Background(), desktop.Request{OperationID: "first", Body: []byte("{}")})
	if err != nil || out.Status != "ok" || len(reached) != 1 || reached[0] != "deactivate first" {
		t.Fatal(out, err, reached)
	}
}

// publisherStore is the access Store a publication writes, with its revision.
type publisherStore struct {
	repo.PublicationStore
	revision, generation uint64
	updates              int
}

func (s *publisherStore) UpdateApproval(_ context.Context, revision uint64, a authority.Approval) error {
	if revision != s.revision {
		return errors.New("stale")
	}
	s.updates++
	s.revision, s.generation = s.revision+1, a.Generation
	return nil
}
func (s *publisherStore) Status(context.Context) (repo.ApprovalStatus, error) {
	return repo.ApprovalStatus{Revision: s.revision, Generation: s.generation, ApprovalPresent: true}, nil
}

type publisherCodec struct{}

func (publisherCodec) ApprovalDigest(authority.Approval) (string, error) {
	return strings.Repeat("a", 64), nil
}

type publisherClock struct{}

func (publisherClock) Now() time.Time { return time.UnixMilli(1700000000000) }

func publisherRoot(t *testing.T, store repo.PublicationStore) *publicationsvc.Service {
	t.Helper()
	root, err := publicationsvc.New(publicationsvc.Dependencies{Effects: &sync.Mutex{}, Projection: &sync.RWMutex{}, Fence: &sync.Mutex{}, State: &sync.Mutex{},
		Claims: func(publicationsvc.Gate, func() bool) (publicationsvc.Claims, error) {
			return publicationsvc.ClaimFunc(func(string) error { return nil }), nil
		},
		Store: store, Codec: publisherCodec{}, Identity: func() repo.PublicationIdentity {
			return repo.PublicationIdentity{OwnerID: "owner", ComputerID: "computer"}
		},
		Clock: func() port.Clock { return publisherClock{} }, Timers: systemclock.System{}, NewID: func() (string, error) { return "id", nil },
		Unavailable: workspacect.StoreUnavailable, PublicationUnknown: PublicationUnknown})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// A publication validates the wire value, then the approval, then asks for the
// other owner's selection; only a selected publication reaches the Store.
func TestPublisherPreparesInOrderAndPublishesTheSelection(t *testing.T) {
	ctx := context.Background()
	store := &publisherStore{revision: 4}
	root := publisherRoot(t, store)
	type selection struct{ name string }
	selected, refused := &selection{"task"}, errors.New("selection refused")
	calls, answer := 0, error(nil)
	p := Publisher{OwnerID: "owner", ComputerID: "computer", Root: root,
		Select: func(_ context.Context, in wire.ComputerAuthorityPublishRequest, a authority.Approval) (any, error) {
			calls++
			if in.SettingsRevision != "8" || a.OwnerID != "owner" || a.Generation != 7 {
				t.Fatal("selection over another request", in.SettingsRevision, a.OwnerID, a.Generation)
			}
			return selected, answer
		}}
	withdrawn, err := p.Deactivate(ctx, "withdraw")
	if err != nil || *withdrawn != (wire.ComputerAuthorityDeactivateResponse{Fence: "1", StoreRevision: "4"}) {
		t.Fatal(withdrawn, err)
	}
	consent := true
	request := wire.ComputerAuthorityPublishRequest{Fence: "1", ExpectedStoreRevision: "4", SettingsRevision: "8", RenewableOwnerConsent: &consent,
		Approval: json.RawMessage(approvalFixture)}
	invalid := request
	invalid.Fence, invalid.Approval = "", json.RawMessage(`{}`)
	if out, err := p.Publish(ctx, "invalid", invalid); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) || calls != 0 {
		t.Fatal(out, err, calls)
	}
	foreign := p
	foreign.OwnerID = "other"
	if out, err := foreign.Publish(ctx, "foreign", request); out != nil || err == nil || calls != 0 {
		t.Fatal("another owner's approval reached the selection", out, err, calls)
	}
	answer = refused
	if out, err := p.Publish(ctx, "refused", request); out != nil || err != refused || calls != 1 || store.updates != 0 {
		t.Fatal(out, err, calls, store.updates)
	}
	answer = nil
	out, err := p.Publish(ctx, "publish", request)
	want := wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "5", SettingsRevision: "8", Generation: "7",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publish"}
	if err != nil || *out != want || store.updates != 1 {
		t.Fatal(out, err, store.updates)
	}
	known := publicationsvc.FixtureOf(root).Known()
	if known.Task != any(selected) || !known.Renewable {
		t.Fatal("the record lost the selection or the consent", known.Task, known.Renewable)
	}
	if err := PublicationUnknown(); err.Error() != "COMPUTER_PUBLICATION_UNKNOWN" {
		t.Fatal(err)
	}
}

// An approval derived from the saved document is published without a request to
// parse it from, for the same owner and Computer only.
func TestPublisherPublishesADerivedApproval(t *testing.T) {
	ctx := context.Background()
	store := &publisherStore{revision: 4}
	root := publisherRoot(t, store)
	calls := 0
	p := Publisher{OwnerID: "owner", ComputerID: "computer", Root: root,
		Select: func(context.Context, wire.ComputerAuthorityPublishRequest, authority.Approval) (any, error) {
			calls++
			return nil, nil
		}}
	if _, err := p.Deactivate(ctx, "withdraw"); err != nil {
		t.Fatal(err)
	}
	approval, err := ParseApproval(json.RawMessage(approvalFixture), "owner", "computer")
	if err != nil {
		t.Fatal(err)
	}
	request := wire.ComputerAuthorityPublishRequest{Fence: "1", ExpectedStoreRevision: "4", SettingsRevision: "8"}
	foreign := approval
	foreign.ComputerID = "other"
	if out, err := p.Approved(ctx, "foreign", foreign, request); out != nil || err == nil || calls != 0 {
		t.Fatal("another Computer's approval reached the selection", out, err, calls)
	}
	out, err := p.Approved(ctx, "publish", approval, request)
	if err != nil || out.StoreRevision != "5" || out.SettingsRevision != "8" || calls != 1 || store.updates != 1 {
		t.Fatal(out, err, calls, store.updates)
	}
}

// The Settings authority needs the owner read and a native workspace before it
// judges the publication, so their absence is no publication refusal.
func TestSourceNeedsItsPartsBeforeThePublication(t *testing.T) {
	ctx := context.Background()
	root := publisherRoot(t, &publisherStore{revision: 4})
	complete := Source{Root: root, Approvals: true, Native: &browseOwner{}, Clock: func() port.Clock { return publisherClock{} }}
	blind, unmounted := complete, complete
	blind.Approvals, unmounted.Native = false, nil
	for name, source := range map[string]Source{"approvals": blind, "native": unmounted} {
		lease, err := source.Authority(ctx, browseReceipt)
		contract, contractErr := source.Contract(ctx, browseReceipt)
		var refusal *publicationsvc.Refusal
		if lease != nil || contract != nil || errors.As(err, &refusal) || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) || !reflect.DeepEqual(contractErr, err) {
			t.Fatal(name, lease, err, contract, contractErr)
		}
	}
	var refusal *publicationsvc.Refusal
	if lease, err := complete.Authority(ctx, browseReceipt); lease != nil || !errors.As(err, &refusal) {
		t.Fatal("unpublished receipt", lease, err)
	}
	p := Publisher{OwnerID: "owner", ComputerID: "computer", Root: root,
		Select: func(context.Context, wire.ComputerAuthorityPublishRequest, authority.Approval) (any, error) {
			return nil, nil
		}}
	if _, err := p.Deactivate(ctx, "withdraw"); err != nil {
		t.Fatal(err)
	}
	receipt, err := p.Publish(ctx, "publish", wire.ComputerAuthorityPublishRequest{Fence: "1", ExpectedStoreRevision: "4", SettingsRevision: "8", Approval: json.RawMessage(approvalFixture)})
	if err != nil {
		t.Fatal(err)
	}
	if lease, err := complete.Authority(ctx, *receipt); lease == nil || err != nil {
		t.Fatal(lease, err)
	}
	if contract, err := complete.Contract(ctx, *receipt); contract == nil || err != nil {
		t.Fatal(contract, err)
	}
}

func TestComposableNeedsIdentityAndParts(t *testing.T) {
	peer := wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
	if err := Composable(peer, "owner", "computer", true, true); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"part":     Composable(peer, "owner", "computer", true, false),
		"owner":    Composable(peer, "", "computer"),
		"computer": Composable(peer, "owner", ""),
		"peer":     Composable(wire.Context{ProfileId: "profile"}, "owner", "computer"),
	} {
		if !reflect.DeepEqual(err, workspacect.StoreUnavailable()) {
			t.Fatal(name, err)
		}
	}
}
