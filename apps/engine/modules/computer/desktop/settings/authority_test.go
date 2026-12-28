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

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
)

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

// carrierFunc answers as the owner of the tasks.
type carrierFunc func(*peer.DocumentFacts, authority.Approval) (any, error)

func (f carrierFunc) Carry(_ context.Context, facts *peer.DocumentFacts, approval authority.Approval) (any, error) {
	return f(facts, approval)
}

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
		Unavailable: workspacect.StoreUnavailable, PublicationUnknown: publicationsvc.PublicationUnknown})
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
		Tasks: carrierFunc(func(facts *peer.DocumentFacts, a authority.Approval) (any, error) {
			calls++
			if facts == nil || string(facts.Snapshot) != "{}" || facts.NowMillis != 5 || facts.Controls.ExecutableSHA256 != strings.Repeat("a", 64) || a.OwnerID != "owner" || a.Generation != 7 {
				t.Fatal("selection over another request", facts, a.OwnerID, a.Generation)
			}
			return selected, answer
		})}
	withdrawn, err := p.Deactivate(ctx, "withdraw")
	if err != nil || *withdrawn != (wire.ComputerAuthorityDeactivateResponse{Fence: "1", StoreRevision: "4"}) {
		t.Fatal(withdrawn, err)
	}
	consent := true
	request := wire.ComputerAuthorityPublishRequest{Fence: "1", ExpectedStoreRevision: "4", SettingsRevision: "8", RenewableOwnerConsent: &consent,
		Approval:            json.RawMessage(approvalFixture),
		TaskCurrentSettings: &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "5", Controls: &wire.TaskSourceControls{ExecutableSha256: strings.Repeat("a", 64)}}}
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
}

// An approval derived from the saved document is published without a request to
// parse it from, for the same owner and Computer only.
func TestPublisherPublishesADerivedApproval(t *testing.T) {
	ctx := context.Background()
	store := &publisherStore{revision: 4}
	root := publisherRoot(t, store)
	calls := 0
	p := Publisher{OwnerID: "owner", ComputerID: "computer", Root: root,
		Tasks: carrierFunc(func(*peer.DocumentFacts, authority.Approval) (any, error) {
			calls++
			return nil, nil
		})}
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
