package boot

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/transport/desktop"
)

// Real Root/execution/connector/Settings policy with deterministic Store/native
// doubles. The separate native test must qualify durable Store semantics.
type renewalStoreFixture struct {
	*settingsStoreFixture
	updates       int
	commitFailure error
	beforeUpdate  func() error
	afterUpdate   func()
}

// A controlled pre-publication observation, not a native revocation receipt.
type renewalApprovalObservationFixture struct {
	*renewalStoreFixture
	failure error
}

func (s *renewalApprovalObservationFixture) WithOwnerApproval(ctx context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	if s.failure != nil {
		return s.failure
	}
	return inspect(accessrepo.Status{Revision: s.revision, Generation: s.approval.Generation, ApprovalPresent: false}, nil)
}

func TestComputerRenewalMissingOwnerApprovalVerificationIsKnownPreWriteRefusal(t *testing.T) {
	for _, mode := range []string{"missing", "unreadable", "already-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, store, _, _ := renewalFixture(t, true)
			store.clock.now = store.approval.ExpiresAt.Add(time.Millisecond)
			observed := &renewalApprovalObservationFixture{renewalStoreFixture: store}
			if mode == "unreadable" {
				observed.failure = errors.New("owner approval observation unavailable")
			}
			if mode == "already-unknown" {
				s.root.rootState().SetUnknown(true)
			}
			s.root.store = observed
			publication := s.root.known()
			approval := publication.Approval.Clone()
			receipt, current, refreshes, revision, unknown := publication.Publication, publication.Current, publication.RefreshCount, store.revision, s.root.rootState().Unknown()
			used := s.root.claims().Len()
			native := s.root.native.(*settingsNativeFixture)
			calls := native.calls
			out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original-missing-approval-check"})
			if mode == "missing" || mode == "already-unknown" {
				if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || len(out.Data) != 0 {
					t.Fatalf("known missing approval became unknown or authorized: %+v %v", out, err)
				}
			} else if err == nil || out != nil {
				t.Fatal("unreadable owner became a known result", out, err)
			}
			if store.updates != 0 || native.calls != calls || s.root.known() != publication || !reflect.DeepEqual(publication.Approval, approval) ||
				publication.Publication != receipt || publication.Current != current || publication.RefreshCount != refreshes || store.revision != revision ||
				s.root.rootState().Unknown() != unknown || s.root.claims().Len() != used {
				t.Fatal("pre-write refusal changed authority, claimed an operation or dispatched native IO")
			}
		})
	}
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

func renewalFixture(t *testing.T, renewable bool) (*computerConnector, *renewalStoreFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, store, endpoint, in := unopenedRenewalFixture(t, renewable)
	out := connectorOpen(t, s, "open", in)
	return s, store, endpoint, out
}

func unopenedRenewalFixture(t *testing.T, renewable bool) (*computerConnector, *renewalStoreFixture, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	s, j, _, endpoint, in := newConnectorFixture(t)
	a := j.approval.Clone()
	a.Capabilities = []authority.Capability{authority.List, authority.Read}
	a.ExpiresAt = j.clock.Now().Add(authority.TaskGrantLifetime)
	j.approval = a.Clone()
	j.PutApproval(a)
	s.root.known().Approval, s.root.known().Renewable = a.Clone(), renewable
	store := &renewalStoreFixture{settingsStoreFixture: j.settingsStoreFixture}
	s.root.store = store
	t.Cleanup(func() { _ = s.Shutdown() })
	return s, store, endpoint, in
}

func TestComputerRenewalFreshOpenAfterIdleWithoutSettingsRead(t *testing.T) {
	for _, closed := range []bool{false, true} {
		for _, elapsed := range []time.Duration{12*time.Hour + time.Millisecond, 72 * time.Hour} {
			for _, mode := range []string{"current", "bounded", "withdrawn", "unknown", "policy-changed"} {
				t.Run(time.Duration(elapsed).String()+"/"+map[bool]string{false: "first", true: "after-close"}[closed]+"/"+mode, func(t *testing.T) {
					s, store, _, in := unopenedRenewalFixture(t, mode != "bounded")
					original := s.root.receipt()
					journal := s.journal.(*connectorJournalFixture)
					if closed {
						opened := connectorOpen(t, s, "first-open", in)
						if _, err := s.Close(context.Background(), "first-close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil {
							t.Fatal(err)
						}
					}
					publications := journal.publications
					store.clock.now = store.clock.Now().Add(elapsed)
					switch mode {
					case "withdrawn":
						_, _ = s.root.rootState().Withdraw()
					case "unknown":
						s.root.rootState().SetUnknown(true)
					case "policy-changed":
						store.approval.Workspaces[0].RootIdentity.Inode = "changed"
					}
					in.RuntimeId, in.ConnectorGeneration = "new-runtime", "2"
					opened, err := s.Open(context.Background(), "new-open", in)
					if mode == "current" {
						if err != nil || opened == nil || store.updates != 1 || journal.publications != publications+1 ||
							s.root.receipt() != original || s.root.known().RefreshCount != 1 {
							t.Fatal("new Open after idle failed/republished owner", err)
						}
					} else if err == nil || opened != nil || store.updates != 0 || journal.publications != publications {
						t.Fatal("invalid consent opened/renewed", mode, err)
					}
				})
			}
		}
	}
}

func renewalList(t *testing.T, methods map[string]desktop.Method, e wire.ComputerConnectorExecution) *desktop.Outcome {
	t.Helper()
	return computerInvoke(t, methods["computer.workspace.list"], wire.ComputerListRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "list", WorkspaceId: "work", RelativePath: "."})
}

func TestComputerRenewalNewRequestsAcrossTwelveTwentyFourSeventyTwoHours(t *testing.T) {
	s, store, endpoint, out := renewalFixture(t, true)
	start := store.clock.Now()
	original := s.root.known().Approval.Clone()
	receipt := s.root.receipt()
	ceiling, err := connectorSlotHandle(t, s).Attachment().owner.ExecutionCeiling(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, hours := range []int{0, 12, 24, 72} {
		store.clock.now = start.Add(time.Duration(hours) * time.Hour)
		if got := renewalList(t, endpoint.methods, out.Execution); got.Status != "ok" {
			t.Fatalf("%dh: %+v", hours, got)
		}
		// The current slot still carries the binding and execution of the
		// independently kept wire Open result.
		if slot := connectorSlotHandle(t, s); connectordesktop.BindingToWire(slot.Binding()) != out.Endpoint.Binding || connectordesktop.ExecutionToWire(slot.Execution()) != out.Execution ||
			s.root.receipt() != receipt || !reflect.DeepEqual(s.root.known().Approval, original) {
			t.Fatal("renewal replaced host, participant or original publication")
		}
		after, err := connectorSlotHandle(t, s).Attachment().owner.ExecutionCeiling(context.Background())
		if err != nil || !reflect.DeepEqual(ceiling, after) {
			t.Fatal("original seal changed", err)
		}
		if !store.approval.ExpiresAt.Equal(store.clock.Now().Add(authority.TaskGrantLifetime)) {
			t.Fatal("unbounded horizon")
		}
	}
	if store.updates != 3 || s.root.known().RefreshCount != 3 {
		t.Fatal("wrong known renewal count", store.updates)
	}
	if j := s.journal.(*connectorJournalFixture); j.publications != 1 || j.withdrawals != 0 {
		t.Fatal("renewal re-created connector")
	}
}

func TestComputerRenewalCoalescesConcurrentNewAdmissions(t *testing.T) {
	s, store, _, _ := renewalFixture(t, true)
	store.clock.now = store.approval.ExpiresAt.Add(24 * time.Hour)
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	route := connectorSlotHandle(t, s).Attachment().route
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := route.admit(context.Background(), authority.List)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if store.updates != 1 || s.root.known().RefreshCount != 1 {
		t.Fatal("duplicate renewal", store.updates)
	}
}

func TestComputerRenewalKeepsExistingExecutionDeadline(t *testing.T) {
	s, store, _, _ := renewalFixture(t, true)
	old, err := connectorSlotHandle(t, s).Attachment().route.admit(context.Background(), authority.List)
	if err != nil {
		t.Fatal(err)
	}
	deadline := old.Deadline()
	store.clock.now = store.approval.ExpiresAt
	if _, err := connectorSlotHandle(t, s).Attachment().route.admit(context.Background(), authority.List); err != nil {
		t.Fatal(err)
	}
	if !old.Deadline().Equal(deadline) {
		t.Fatal("old deadline extended")
	}
	if err := old.WithSnapshot(context.Background(), old.Binding().ParticipantID, func(port.AccessSnapshot) error { t.Fatal("old lease disclosed"); return nil }); err == nil {
		t.Fatal("expired old lease renewed")
	}
}

func TestComputerRenewalSettingsFixedLeaseAllowsOnlyAcknowledgedTimeChange(t *testing.T) {
	for _, change := range []string{"renew", "renew-and-revision", "renew-expired-lease", "withdraw"} {
		t.Run(change, func(t *testing.T) {
			s, store, _, _ := renewalFixture(t, true)
			clock := store.clock
			clock.now = store.approval.ExpiresAt.Add(-authority.ApprovalRefreshLeadTime - time.Millisecond)
			s.root.native.(*settingsNativeFixture).after = func() {
				clock.now = clock.now.Add(2 * time.Millisecond)
				if change == "withdraw" {
					_, _ = s.root.rootState().Withdraw()
					return
				}
				if err := s.root.refreshCurrentApproval(context.Background()); err != nil {
					t.Fatal(err)
				}
				if change == "renew-and-revision" {
					store.revision++
				}
				if change == "renew-expired-lease" {
					clock.now = clock.now.Add(16 * time.Second)
				}
			}
			out, err := s.root.settingsReads().List(context.Background(), wire.ComputerSettingsListRequest{Publication: s.root.receipt(), WorkspaceId: "work", RelativePath: "."})
			if change == "renew" {
				if err != nil || out == nil || store.updates != 1 {
					t.Fatalf("known expiry-only commit refused: %+v %v", out, err)
				}
			} else if err == nil || out != nil {
				t.Fatal("real change or old deadline hidden")
			}
		})
	}
}

func TestComputerRenewalSettingsSnapshotAcrossKnownCommit(t *testing.T) {
	s, store, _, _ := renewalFixture(t, true)
	clock := store.clock
	clock.now = store.approval.ExpiresAt.Add(-authority.ApprovalRefreshLeadTime - time.Millisecond)
	native := &settingsSnapshotNative{}
	s.root.native = native
	native.after = func() {
		clock.now = clock.now.Add(2 * time.Millisecond)
		if err := s.root.refreshCurrentApproval(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	out, err := s.root.settingsReads().Snapshot(context.Background(), wire.ComputerSettingsSnapshotRequest{Publication: s.root.receipt(), WorkspaceId: "work", RelativePath: "note.md"})
	if err != nil || out == nil || out.Bytes != 10 || store.updates != 1 || native.calls != 1 {
		t.Fatalf("snapshot across known commit: %+v %v", out, err)
	}
}

func TestComputerRenewalRefusesBoundedChangedRevokedAndUnknownConsent(t *testing.T) {
	for _, change := range []string{"bounded", "withdraw", "root", "excluded", "capability", "participant", "backend", "publication", "unknown", "unacknowledged-expiry"} {
		t.Run(change, func(t *testing.T) {
			s, store, endpoint, out := renewalFixture(t, change != "bounded")
			store.clock.now = store.approval.ExpiresAt
			switch change {
			case "withdraw":
				_, _ = s.root.rootState().Withdraw()
			case "root":
				store.approval.Workspaces[0].RootIdentity.Inode = "changed"
			case "excluded":
				store.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/disposable/private"}}
			case "capability":
				store.approval.Capabilities = []authority.Capability{authority.Read}
			case "participant":
				store.RevokeParticipant(out.Execution.ParticipantId)
			case "backend":
				s.root.peer.BackendGeneration = "changed"
			case "publication":
				s.root.known().Publication.SettingsRevision = "other"
			case "unknown":
				s.root.rootState().SetUnknown(true)
			case "unacknowledged-expiry":
				store.approval.ExpiresAt = store.approval.ExpiresAt.Add(time.Hour)
			}
			if got := renewalList(t, endpoint.methods, out.Execution); got.Status == "ok" || store.updates != 0 {
				t.Fatal("invalid consent renewed", change, got, store.updates)
			}
		})
	}
}

func TestComputerRenewalUnknownCommitNeverRetry(t *testing.T) {
	for _, fault := range []string{"lost-ack", "readback-mismatch"} {
		t.Run(fault, func(t *testing.T) {
			s, store, _, _ := renewalFixture(t, true)
			store.clock.now = store.approval.ExpiresAt
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "lost-ack":
				store.commitFailure = &accessrepo.CommitFailure{Unknown: true}
			case "readback-mismatch":
				store.afterUpdate = func() { store.revision++ }
			}
			if err := s.root.refreshCurrentApproval(ctx); err == nil {
				t.Fatal("uncertain commit accepted")
			}
			if !s.root.rootState().Unknown() || s.root.known().Current != nil || s.root.known().RefreshCount != 0 {
				t.Fatal("uncertain view became known")
			}
			for range 2 {
				if err := s.root.refreshCurrentApproval(context.Background()); err == nil {
					t.Fatal("unknown retried")
				}
			}
			if store.updates != 1 {
				t.Fatal("duplicate Store commit", store.updates)
			}
		})
	}
}

func TestComputerRenewalKnownCommitSurvivesClosureWithoutNewAuthority(t *testing.T) {
	for _, fault := range []string{"withdraw", "host-close", "lifetime-cancel", "caller-cancel"} {
		t.Run(fault, func(t *testing.T) {
			s, store, _, _ := renewalFixture(t, true)
			store.clock.now = store.approval.ExpiresAt
			original := s.root.receipt()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			guard := connectorSlotHandle(t, s).Attachment().guard
			store.afterUpdate = func() {
				switch fault {
				case "withdraw":
					_, _ = s.root.rootState().Withdraw()
				case "host-close":
					guard.Close()
				case "lifetime-cancel":
					s.cancel()
				case "caller-cancel":
					cancel()
				}
			}
			if err := s.root.refreshCurrentApproval(ctx); err == nil {
				t.Fatal("closed/cancelled operation authorized")
			}
			if s.root.rootState().Unknown() || s.root.known().RefreshCount != 1 || s.root.known().Current == nil ||
				s.root.receipt() != original || store.updates != 1 {
				t.Fatal("known Store acknowledgement lost")
			}
			if err := s.root.freezeForRetirement(context.Background()); err != nil {
				t.Fatal("known acknowledgement prevented clean retirement", err)
			}
			if _, err := connectorSlotHandle(t, s).Attachment().route.admit(context.Background(), authority.List); err == nil || store.updates != 1 {
				t.Fatal("closed authority revived or effect repeated")
			}
		})
	}
}

func TestComputerRenewalKnownPreWriteRevocationDoesNotBecomeUnknown(t *testing.T) {
	s, store, _, _ := renewalFixture(t, true)
	store.clock.now = store.approval.ExpiresAt
	previous := store.approval.Clone()
	store.beforeUpdate = func() error {
		_, _ = s.root.rootState().Withdraw()
		return authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
	if err := s.root.refreshCurrentApproval(context.Background()); err == nil || s.root.rootState().Unknown() ||
		s.root.known().RefreshCount != 0 || !reflect.DeepEqual(store.approval, previous) {
		t.Fatal("known revocation corrupted acknowledgement/uncertainty")
	}
	if _, err := connectorSlotHandle(t, s).Attachment().route.admit(context.Background(), authority.List); err == nil || store.updates != 1 {
		t.Fatal("revocation renewed or repeated")
	}
	if err := s.root.freezeForRetirement(context.Background()); err != nil {
		t.Fatal("known pre-write refusal blocked retirement", err)
	}
}

func TestComputerRenewalWithdrawalBeforePublicationNeverExtendsConsent(t *testing.T) {
	for _, scope := range []string{"connector", "owner-only"} {
		for _, fault := range []string{"withdraw", "host-close", "lifetime-cancel", "caller-cancel", "stale-observation"} {
			if scope == "owner-only" && (fault == "host-close" || fault == "lifetime-cancel") {
				continue
			}
			t.Run(scope+"/"+fault, func(t *testing.T) {
				s, store, _, _ := renewalFixture(t, true)
				store.clock.now = store.approval.ExpiresAt
				previous, revision := store.approval.Clone(), store.revision
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				guard := connectorSlotHandle(t, s).Attachment().guard
				store.beforeUpdate = func() error {
					switch fault {
					case "withdraw":
						_, _ = s.root.rootState().Withdraw()
					case "host-close":
						guard.Close()
					case "lifetime-cancel":
						s.cancel()
					case "caller-cancel":
						cancel()
					case "stale-observation":
						store.clock.now = store.clock.Now().Add(authority.ApprovalRefreshObservationAge + time.Millisecond)
					}
					return nil // No fabricated Store refusal: final owner gate must stop publication.
				}
				var selected *publication.Renewal
				if scope == "connector" {
					selected = connectorSlotHandle(t, s).Attachment().renewal
				}
				if err := s.root.refreshApproval(ctx, selected); err == nil || s.root.rootState().Unknown() || store.updates != 1 ||
					store.revision != revision || !reflect.DeepEqual(store.approval, previous) ||
					s.root.known().RefreshCount != 0 || s.root.known().Current != nil {
					t.Fatal("withdrawn/cancelled/stale consent published or became uncertain", err)
				}
				if err := s.root.freezeForRetirement(context.Background()); err != nil {
					t.Fatal("known pre-publication refusal blocked retirement", err)
				}
			})
		}
	}
}

func TestComputerRenewalBackwardClockKeepsTypedReadRefusal(t *testing.T) {
	s, store, endpoint, out := renewalFixture(t, true)
	store.clock.now = store.clock.Now().Add(-time.Minute)
	e := out.Execution
	body := wire.ComputerReadRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "backward-read", WorkspaceId: "work", RelativePath: "note.md"}
	got := computerInvoke(t, endpoint.methods["computer.workspace.read"], body)
	var refusal wire.ComputerReadRefusal
	if got.Status != "refused" || wire.Validate("ComputerReadRefusal", got.Data) != nil ||
		json.Unmarshal(got.Data, &refusal) != nil || refusal.Request == nil || *refusal.Request != body ||
		refusal.Source != "authority-store" || refusal.Retry != "never" || store.updates != 0 ||
		s.root.native.(*settingsNativeFixture).calls != 0 {
		t.Fatal("known planner refusal lost request or dispatched native IO", got)
	}
}

func TestComputerRenewalDoesNotChangeTypedReadRefusal(t *testing.T) {
	_, store, endpoint, out := renewalFixture(t, true)
	store.clock.now = store.approval.ExpiresAt
	store.commitFailure = &accessrepo.CommitFailure{Unknown: true}
	e := out.Execution
	body := wire.ComputerReadRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "read", WorkspaceId: "work", RelativePath: "note.md"}
	got := computerInvoke(t, endpoint.methods["computer.workspace.read"], body)
	var refusal wire.ComputerReadRefusal
	if got.Status != "refused" || json.Unmarshal(got.Data, &refusal) != nil || refusal.Request == nil || *refusal.Request != body || refusal.Retry != "never" {
		t.Fatal("original request/refusal lost", got)
	}
}

// One proactive attempt renews the approval to the current clock's horizon.
// The session service paces the attempts and stops them (session renewal
// tests); it hands the attempt no tick time, so tick time is never consent.
func TestComputerRenewalProactiveHeartbeatAndStop(t *testing.T) {
	s, store, _, _ := renewalFixture(t, true)
	store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Renew(ctx, connectorSlotHandle(t, s).Attachment()); err != nil || store.updates != 1 || s.root.known().RefreshCount != 1 {
		t.Fatal("proactive renewal missing", err, store.updates)
	}
	if !store.approval.ExpiresAt.Equal(store.clock.Now().Add(authority.TaskGrantLifetime)) {
		t.Fatal("wrong proactive horizon")
	}
	cancel()
	if err := s.Renew(ctx, connectorSlotHandle(t, s).Attachment()); err == nil || store.updates != 1 {
		t.Fatal("an ended renewal renewed", err, store.updates)
	}
}

func TestComputerRenewalClosedConnectorDoesNotBlockSettings(t *testing.T) {
	s, store, _, out := renewalFixture(t, true)
	if _, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err != nil {
		t.Fatal(err)
	}
	if s.root.attachedRenewal() != nil {
		t.Fatal("closed scope retained as current")
	}
	start := store.clock.Now()
	for _, hours := range []int{12, 24, 72} {
		store.clock.now = start.Add(time.Duration(hours) * time.Hour)
		if got, err := s.root.settingsReads().List(context.Background(), wire.ComputerSettingsListRequest{Publication: s.root.receipt(), WorkspaceId: "work", RelativePath: "."}); err != nil || got == nil {
			t.Fatal("closed scope poisoned independent Settings", hours, err)
		}
		if s.root.attachedRenewal() != nil || connectorSlotUsable(s) {
			t.Fatal("Settings reopened connector")
		}
	}
	if store.updates != 3 {
		t.Fatal("wrong owner-only renewal count", store.updates)
	}
}

func TestComputerRenewalSettingsWithoutConnectorKeepsConsentGuards(t *testing.T) {
	for _, mode := range []string{"current", "withdrawn", "bounded", "unknown", "policy-changed"} {
		t.Run(mode, func(t *testing.T) {
			root, fixture, native, request := settingsFixture(t)
			store := &renewalStoreFixture{settingsStoreFixture: fixture}
			root.store, root.known().Renewable = store, mode != "bounded"
			fixture.clock.now = fixture.approval.ExpiresAt.Add(72 * time.Hour)
			switch mode {
			case "withdrawn":
				_, _ = root.rootState().Withdraw()
			case "unknown":
				root.rootState().SetUnknown(true)
			case "policy-changed":
				fixture.approval.Workspaces[0].RootIdentity.Inode = "changed"
			}
			got, err := root.settingsReads().List(context.Background(), request)
			if mode == "current" {
				if err != nil || got == nil || store.updates != 1 || native.calls != 1 || root.attachedRenewal() != nil {
					t.Fatal("owner-only renewal failed", err)
				}
			} else if err == nil || got != nil || store.updates != 0 || native.calls != 0 {
				t.Fatal("invalid owner consent renewed/disclosed", mode, err)
			}
		})
	}
}

// parkedRenewal parks the next renewal inside its Store write.
func parkedRenewal(store *renewalStoreFixture) (entered, release chan struct{}) {
	entered, release = make(chan struct{}), make(chan struct{})
	store.beforeUpdate = func() error {
		close(entered)
		<-release
		store.beforeUpdate = nil
		return nil
	}
	return entered, release
}

// P10b pin. A renewal takes the effects gate before the approval projection
// and holds the projection for writing from its plan through its
// acknowledged readback. A Settings read waits for the whole renewal, then
// sees the renewed expiry under the incremented refresh count. A Settings
// reader holding the projection holds back a renewal that already has the
// effects gate.
func TestComputerRenewalHoldsTheProjectionAcrossCommitAndReadback(t *testing.T) {
	ctx := context.Background()
	s, store, _, _ := renewalFixture(t, true)
	store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
	parts := connectorSlotHandle(t, s).Attachment()
	current, err := s.root.settingsAuthority(ctx, s.root.receipt())
	if err != nil {
		t.Fatal(err)
	}
	s.root.approvalProjection.RLock()
	renewed := make(chan error, 1)
	go func() { renewed <- s.Renew(ctx, parts) }()
	heldEventually(t, "the effects gate before the projection", func() bool { return mutexHeld(&s.root.effects) })
	if store.updates != 0 {
		s.root.approvalProjection.RUnlock()
		t.Fatal("renewal wrote without the projection")
	}
	s.root.approvalProjection.RUnlock()
	if err := <-renewed; err != nil || store.updates != 1 || s.root.known().RefreshCount != 1 {
		t.Fatal("renewal behind a Settings reader", err, store.updates)
	}
	store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
	entered, release := parkedRenewal(store)
	go func() { renewed <- s.Renew(ctx, parts) }()
	<-entered
	if !mutexHeld(&s.root.effects) || !writeHeld(&s.root.approvalProjection) {
		close(release)
		<-renewed
		t.Fatal("renewal wrote outside the effects gate or the write-held projection")
	}
	var expiry time.Time
	observed := make(chan error, 1)
	go func() {
		observed <- current.WithCurrent(ctx, func(a *authority.Approval) error { expiry = a.ExpiresAt; return nil })
	}()
	select {
	case err := <-observed:
		close(release)
		<-renewed
		t.Fatal("Settings read crossed an unacknowledged renewal", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-renewed; err != nil || store.updates != 2 || s.root.known().RefreshCount != 2 {
		t.Fatal("parked renewal", err, store.updates)
	}
	if err := <-observed; err != nil || !expiry.Equal(store.approval.ExpiresAt) || !expiry.Equal(s.root.known().CurrentApproval().ExpiresAt) {
		t.Fatal("Settings read after the renewal", err, expiry)
	}
}

// P10b pin. Retirement waits for an in-flight renewal on the effects gate;
// the renewal's known commit is kept, and every later renewal refuses before
// its claim or any write.
func TestComputerRenewalRetirementWaitsForAnInflightRenewal(t *testing.T) {
	ctx := context.Background()
	s, store, _, _ := renewalFixture(t, true)
	store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
	parts := connectorSlotHandle(t, s).Attachment()
	entered, release := parkedRenewal(store)
	renewed := make(chan error, 1)
	go func() { renewed <- s.Renew(ctx, parts) }()
	<-entered
	retired := make(chan error, 1)
	go func() { retired <- s.root.freezeForRetirement(ctx) }()
	select {
	case err := <-retired:
		close(release)
		<-renewed
		t.Fatal("retirement crossed an in-flight renewal", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-renewed; err != nil || store.updates != 1 || s.root.known().RefreshCount != 1 {
		t.Fatal("in-flight renewal", err)
	}
	if err := <-retired; err != nil || !s.root.rootState().Retiring() {
		t.Fatal("retirement after the renewal", err)
	}
	claims := s.root.claims().Len()
	store.clock.now = store.approval.ExpiresAt.Add(-4 * time.Minute)
	if err := s.root.refreshCurrentApproval(ctx); err == nil || store.updates != 1 || s.root.claims().Len() != claims {
		t.Fatal("renewal after retirement", err, store.updates)
	}
}

// renewalDeadlineStore records how long each Store call of one renewal may
// take, measured from the root clock.
type renewalDeadlineStore struct {
	*renewalStoreFixture
	now           time.Time
	reads, writes []time.Duration
}

func (s *renewalDeadlineStore) remaining(ctx context.Context) time.Duration {
	if until, ok := ctx.Deadline(); ok {
		return until.Sub(s.now)
	}
	return 0
}

func (s *renewalDeadlineStore) WithOwnerApproval(ctx context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	s.reads = append(s.reads, s.remaining(ctx))
	return s.renewalStoreFixture.WithOwnerApproval(ctx, inspect)
}

func (s *renewalDeadlineStore) UpdateApprovalWithPublication(ctx context.Context, revision uint64, a authority.Approval, publish func(func() error) error) error {
	s.writes = append(s.writes, s.remaining(ctx))
	return s.renewalStoreFixture.UpdateApprovalWithPublication(ctx, revision, a, publish)
}

// P10b pin. The proactive poll bounds its whole renewal to five seconds, a
// renewal before an operation carries only its caller's deadline, and either
// readback has five seconds of its own.
func TestComputerRenewalKeepsBothFiveSecondBounds(t *testing.T) {
	for name, tc := range map[string]struct {
		renew func(*computerConnector, *connectorParts) error
		poll  time.Duration
	}{
		"proactive poll": {func(s *computerConnector, parts *connectorParts) error { return s.Renew(context.Background(), parts) }, 5 * time.Second},
		"before an operation": {func(s *computerConnector, _ *connectorParts) error {
			return s.root.refreshCurrentApproval(context.Background())
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s, fixture, _, _ := renewalFixture(t, true)
			fixture.clock.now = fixture.approval.ExpiresAt
			store := &renewalDeadlineStore{renewalStoreFixture: fixture, now: s.root.publicationClock().Now()}
			s.root.store, s.root.clock = store, &computerClockFixture{now: store.now}
			if err := tc.renew(s, connectorSlotHandle(t, s).Attachment()); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(store.reads, []time.Duration{tc.poll, 5 * time.Second}) || !slices.Equal(store.writes, []time.Duration{tc.poll}) {
				t.Fatal(store.reads, store.writes)
			}
		})
	}
}

// bareStore has none of the Store's optional publication reads and writes.
type bareStore struct{ computerIngressStore }

// wholeStore has all of them and records which one was reached.
type wholeStore struct {
	bareStore
	reached []string
	failure error
}

func (s *wholeStore) Status(context.Context) (accessrepo.Status, error) {
	s.reached = append(s.reached, "status")
	return accessrepo.Status{Revision: 7, Generation: 3, ApprovalPresent: true}, s.failure
}
func (s *wholeStore) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	s.reached = append(s.reached, "owner")
	return inspect(accessrepo.Status{Revision: 8, Generation: 4, ApprovalPresent: true}, &authority.Approval{OwnerID: "owner"})
}
func (s *wholeStore) UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error {
	s.reached = append(s.reached, "renew")
	return s.failure
}
func (s *wholeStore) TransitionEffectSnapshot(context.Context, string, journal.Phase, journal.Receipt) (accessrepo.Status, error) {
	s.reached = append(s.reached, "transition")
	return accessrepo.Status{Revision: 9, Generation: 5}, s.failure
}

// P10d pin. The publication service reads the Store the root holds when it
// calls, sees its status as a plain value, and is refused each optional
// capability the Store lacks.
func TestRootStoreFollowsTheHeldStoreAndRefusesWhatItLacks(t *testing.T) {
	ctx := context.Background()
	root := &ComputerIngress{}
	held := rootStore{root: root}
	root.store = bareStore{}
	if held.Renewable() {
		t.Fatal("renewable without the renewal publication")
	}
	if err := held.WithOwnerApproval(ctx, func(port.ApprovalStatus, *authority.Approval) error { t.Fatal("inspected"); return nil }); !settingsUnavailable(err) {
		t.Fatal(err)
	}
	if err := held.UpdateApprovalWithPublication(ctx, 1, authority.Approval{}, nil); !settingsUnavailable(err) {
		t.Fatal(err)
	}
	if got, err := held.TransitionEffectSnapshot(ctx, "original", "", journal.Receipt{}); got != (port.ApprovalStatus{}) || !settingsUnavailable(err) {
		t.Fatal(got, err)
	}
	failure := errors.New("store failure")
	store := &wholeStore{failure: failure}
	root.store = store
	if !held.Renewable() {
		t.Fatal("renewal publication unseen")
	}
	if got, err := held.Status(ctx); got != (port.ApprovalStatus{Revision: 7, Generation: 3, ApprovalPresent: true}) || err != failure {
		t.Fatal(got, err)
	}
	refused := errors.New("refused by inspect")
	if err := held.WithOwnerApproval(ctx, func(status port.ApprovalStatus, a *authority.Approval) error {
		if status != (port.ApprovalStatus{Revision: 8, Generation: 4, ApprovalPresent: true}) || a.OwnerID != "owner" {
			t.Fatal(status, a)
		}
		return refused
	}); err != refused {
		t.Fatal(err)
	}
	if err := held.UpdateApprovalWithPublication(ctx, 1, authority.Approval{}, nil); err != failure {
		t.Fatal(err)
	}
	if got, err := held.TransitionEffectSnapshot(ctx, "original", "", journal.Receipt{}); got != (port.ApprovalStatus{Revision: 9, Generation: 5}) || err != failure {
		t.Fatal(got, err)
	}
	if strings.Join(store.reached, ",") != "status,owner,renew,transition" {
		t.Fatal(store.reached)
	}
	if held.OutcomeUnknown(failure) || !held.OutcomeUnknown(&accessrepo.CommitFailure{Unknown: true}) {
		t.Fatal("outcome classification")
	}
}
