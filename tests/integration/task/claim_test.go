package task_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Real Root/execution/connector/Settings policy with deterministic Store/native
// doubles. The separate native test must qualify durable Store semantics.
type renewalStoreFixture struct {
	readConnectorJournal
	updates       int
	commitFailure error
	beforeUpdate  func() error
	afterUpdate   func()
}

func (s *renewalStoreFixture) UpdateApproval(ctx context.Context, revision uint64, a authority.Approval) error {
	return s.updateApproval(ctx, revision, a, func(publish func() error) error { return publish() })
}

func (s *renewalStoreFixture) UpdateApprovalWithPublication(ctx context.Context, revision uint64, a authority.Approval, withPublication func(func() error) error) error {
	return s.updateApproval(ctx, revision, a, withPublication)
}

func (s *renewalStoreFixture) updateApproval(ctx context.Context, revision uint64, a authority.Approval, withPublication func(func() error) error) error {
	s.updates++
	if s.beforeUpdate != nil {
		if err := s.beforeUpdate(); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if revision != s.revision || !authority.SameApprovalPolicy(s.approval, a) {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if err := withPublication(func() error {
		s.approval = a.Clone()
		s.PutApproval(a)
		s.revision++
		return nil
	}); err != nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if s.afterUpdate != nil {
		s.afterUpdate()
	}
	return s.commitFailure
}

// The lock order at each root claim. The claim gate is the root state lock,
// last in the order, and no claim runs inside the activation fence. Publish,
// a read-intent admission and the continuity withdrawal claim inside the effects
// gate; a renewal claims inside both the effects gate and the write-held
// approval projection; Deactivate and a connector Open claim outside both.
func TestRootClaimSitesKeepTheLockOrder(t *testing.T) {
	ctx := context.Background()
	effects := rootClaimSite{effects: true}
	t.Run("publish and admit", func(t *testing.T) {
		p := newTaskPublicationFixture(t)
		probe := probeRootClaims(t, p.ingress)
		receipt := p.publish(t, nil)
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{{}, effects}) {
			t.Fatal("Deactivate and Publish claim sites", got)
		}
		if _, err := p.ingress.Admit(ctx, "admit-site", readIntentAdmission{Publication: *receipt, SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{p.metadata.WorkspaceID}}); err != nil {
			t.Fatal(err)
		}
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{effects}) {
			t.Fatal("Admit claim site", got)
		}
	})
	t.Run("continuity", func(t *testing.T) {
		original := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
		planned := journal.Receipt{EffectID: "withdraw-effect", Digest: strings.Repeat("a", 64)}
		root := withClaims(&ComputerIngress{store: &continuityReadFixture{original: original, planned: planned}})
		if _, err := root.rootState().Withdraw(); err != nil {
			t.Fatal(err)
		}
		probe := probeRootClaims(t, root)
		if _, err := root.withdrawForContinuity(ctx, original, planned); err != nil {
			t.Fatal(err)
		}
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{effects}) {
			t.Fatal("continuity claim site", got)
		}
	})
	t.Run("renewal", func(t *testing.T) {
		s, store, in := claimConnector(t, true)
		parts := openClaimSlot(t, s, "open", in)
		store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)

		probe := probeRootClaims(t, s.root)
		if err := s.Renew(ctx, parts); err != nil || store.updates != 1 {
			t.Fatal("renewal", err, store.updates)
		}
		if got := probe.take(); !slices.Equal(got, []rootClaimSite{{effects: true, projection: true}}) {
			t.Fatal("renewal claim site", got)
		}
	})
	t.Run("connector open", func(t *testing.T) {
		s, _, in := claimConnector(t, false)
		probe := probeRootClaims(t, s.root)
		openClaimSlot(t, s, "open-site", in)
		if got := probe.take(); len(got) == 0 || got[0] != (rootClaimSite{}) {
			t.Fatal("connector Open claim site", got)
		}
	})
}

func claimConnector(t *testing.T, renewable bool) (*computerConnector, *renewalStoreFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	a := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3,
		Workspaces:   []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}},
		Capabilities: []authority.Capability{authority.List}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	if renewable {
		a.Capabilities = append(a.Capabilities, authority.Read)
		a.ExpiresAt = clock.Now().Add(authority.TaskGrantLifetime)
	}
	base := &taskPublicationStore{chatComputerStore: &chatComputerStore{Repository: accessrepo.New(), approval: a.Clone(), clock: clock, revision: 4}}
	base.PutApproval(a)
	receipt := wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3", ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}
	root := withKnown(withClaims(&ComputerIngress{store: base, native: &computerWorkspaceFixture{}, clock: clock, ownerID: "owner", computerID: "computer", peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}}), receipt, a.Clone())
	if _, err := root.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	root.known().Renewable = renewable
	s := readConnector(t, &taskReadSourceFixture{publication: &taskPublicationFixture{ingress: root, store: base}}, &connectorEndpointFixture{})
	t.Cleanup(func() { _ = s.Shutdown() })
	store := &renewalStoreFixture{readConnectorJournal: readConnectorJournal{base}}
	root.store = store
	return s, store, wire.ComputerConnectorOpen{Publication: receipt, RuntimeId: "runtime", ConnectorGeneration: "9007199254740993", LaunchDigest: strings.Repeat("b", 64)}
}

func openClaimSlot(t *testing.T, s *computerConnector, operation string, in wire.ComputerConnectorOpen) *container.ConnectorParts {
	t.Helper()
	if out, err := s.Open(context.Background(), operation, in); err != nil || out == nil {
		t.Fatal("no Open result", err)
	}
	release, err := session.FixtureOf(s.Service).Hold(context.Background())
	if err != nil {
		t.Fatal("no usable current slot", err)
	}
	defer release()
	current := reflect.ValueOf(s.Service).Elem().FieldByName("current")
	if current.IsNil() || current.Elem().FieldByName("closing").Bool() || current.Elem().FieldByName("startupUncertain").Bool() {
		t.Fatal("no usable current slot")
	}
	return (*session.Slot[*container.ConnectorParts])(current.UnsafePointer()).Attachment()
}
