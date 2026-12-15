package boot

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"

	wire "github.com/legrch/farol/gen/desktop/v1"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Real existing root, connector and ledger owners; injected journals, endpoint,
// workspace and process doubles only. No native/host/client closure qualification.
type recoveryClosingEndpoint struct {
	connectorEndpoint
	after func()
}

func (e recoveryClosingEndpoint) Close(ctx context.Context) error {
	err := e.connectorEndpoint.Close(ctx)
	e.after()
	return err
}

func closeRecoveryFixture(t *testing.T, s *computerConnector, in wire.ComputerConnectorOpen) (wire.ComputerConnectorOpen, string) {
	t.Helper()
	closed, err := s.Close(context.Background(), "recovery-close", wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(s.slotNow().Opened().Endpoint.Binding)})
	if err != nil || closed == nil || !closed.Closed || closed.Recovery == nil || desktop.ValidateValue("ComputerConnectorClosed", closed) != nil {
		t.Fatal("missing successful Close disposition", closed, err)
	}
	in.RecoveryFrom = &closed.Binding
	in.RuntimeId = "recovery-runtime"
	in.ConnectorGeneration = closed.Binding.ConnectorGeneration
	return in, *closed.Recovery
}

func TestConnectorRecoverySettledExactReopenRetainsOriginal(t *testing.T) {
	s, access, journal, native, in := connectorMutationFixture(t)
	originalSlot := s.slotNow()
	first, err := s.mutate(context.Background(), originalSlot, "original", "original-call", connectorWriteFixture())
	if err != nil {
		t.Fatal(err)
	}
	record := s.mutations.fixture().Records()["original"]
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" || s.mutations.fixture().State().Frozen || s.sessionFixture().Closed().Publication != connectordesktop.PublicationFromWire(in.Publication) || s.sessionFixture().Closed().Binding != originalSlot.Opened().Endpoint.Binding {
		t.Fatal("Close changed owner provenance or froze ledger", disposition)
	}
	out, err := s.Open(context.Background(), "recovery-open", in)
	if err != nil || out == nil || out.Endpoint.Binding.RuntimeId != in.RuntimeId || out.Endpoint.Binding.ConnectorGeneration != originalSlot.Opened().Endpoint.Binding.ConnectorGeneration ||
		connectordesktop.PublicationFromWire(in.Publication) != s.sessionFixture().Closed().Publication || access.publications != 2 || s.mutations.fixture().State().Reserved {
		t.Fatal("exact settled recovery failed", out, err)
	}
	observed, err := s.observeMutation(context.Background(), s.slotNow(), "original", mutationct.ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"})
	if err != nil || observed == nil || observed.Origin != first.Origin || observed.Receipt.AfterSHA256 != first.Receipt.AfterSHA256 ||
		s.mutations.fixture().Records()["original"] != record || journal.admits != 1 || native.calls != 1 {
		t.Fatal("recovery replaced or replayed original result", observed, err)
	}
	if err := s.closeSlot(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(context.Background(), "recovery-replay", in); err == nil || access.publications != 2 {
		t.Fatal("same origin replayed")
	}
}

func TestConnectorRecoveryUnknownMutationRetainsManualObservation(t *testing.T) {
	s, access, journal, native, in := connectorMutationFixture(t)
	journal.saveFault = "after"
	if out, err := s.mutate(context.Background(), s.slotNow(), "original", "call", connectorWriteFixture()); err != nil || out == nil || out.Publication != "memory_only" {
		t.Fatal("fixture did not lose durable publication ACK", out, err)
	}
	record := s.mutations.fixture().Records()["original"]
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "operation_unknown" {
		t.Fatal("saved bytes upgraded original uncertainty", disposition)
	}
	if out, err := s.Open(context.Background(), "automatic", in); out != nil || err == nil || access.publications != 1 {
		t.Fatal("unknown mutation admitted automatic recovery")
	}
	in.RecoveryFrom = nil
	if _, err := s.Open(context.Background(), "manual", in); err != nil {
		t.Fatal(err)
	}
	out, err := s.observeMutation(context.Background(), s.slotNow(), "original", mutationct.ConnectorObservation{WorkspaceID: "work", RelativePath: "note.md"})
	if err != nil || out == nil || out.Publication != "memory_only" || s.mutations.fixture().Records()["original"] != record || record.settled || journal.admits != 1 || native.calls != 1 || journal.loads != 0 {
		t.Fatal("manual observation reset unknown mutation", out, err)
	}
}

func TestConnectorRecoverySettledProcessRetainsResultAndBlocksControl(t *testing.T) {
	s, journal, child, in := processWireFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations.dependencies.repository = publisher
	started := processWireStarted(t, s)
	originalSlot := s.slotNow()
	child.terminal = true
	collectionDone := processCollectionDone(s, started.OperationId)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	record := s.mutations.fixture().Records()[started.OperationId]
	original := record.process
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" || original.publication != publisher.digest {
		t.Fatal("known process result did not settle Close", disposition)
	}
	start := s.start
	entered, release := make(chan struct{}), make(chan struct{})
	s.start = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		close(entered)
		<-release
		return start(ctx, binding, methods)
	}
	done := make(chan error, 1)
	go func() { _, err := s.Open(context.Background(), "automatic", in); done <- err }()
	<-entered
	if out, err := s.cancelProcess(context.Background(), originalSlot, "reserved-cancel", started.OperationId, started.Handle); out != nil || err == nil ||
		original.cancelDone != nil || original.cancelling || s.root.claims().State("reserved-cancel") != fence.Absent {
		t.Error("control entered during recovery reservation", out, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	out, err := s.observeProcess(context.Background(), s.slotNow(), started.OperationId, processct.ReadRequest{Handle: started.Handle})
	if err != nil || out == nil || out.State != processct.Terminal || out.StdoutBase64 != "c2F2ZWQ=" ||
		s.mutations.fixture().Records()[started.OperationId] != record || record.process != original || publisher.publishes != 1 || journal.reserves != 1 || child.spawns != 1 || child.cancels != 0 {
		t.Fatal("recovery changed original process result/control", out, err)
	}
}

func TestConnectorRecoveryBlockedLedgerConsumesAttempt(t *testing.T) {
	for _, mode := range []string{"pending", "unknown", "running", "cancelling", "cancel-unknown", "collection-error", "capturing", "publication-unknown", "collector-missing", "frozen", "draining", "unqualified", "shared-authority-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			done := make(chan struct{})
			close(done)
			record := &settingsMutationOperation{settled: true}
			want := "pending_operation"
			switch mode {
			case "pending":
				record.pending = true
			case "unknown":
				record.settled, want = false, "operation_unknown"
			case "running":
				record.process = &connectorProcessOperation{collectionDone: make(chan struct{})}
			case "cancelling":
				record.process = &connectorProcessOperation{collectionDone: done, cancelling: true}
			case "cancel-unknown":
				record.process = &connectorProcessOperation{collectionDone: done, cancelUnknown: true}
				want = "operation_unknown"
			case "collection-error":
				record.process = &connectorProcessOperation{collectionDone: done, collectionErr: errors.New("lost collection")}
				want = "operation_unknown"
			case "capturing":
				record.process = &connectorProcessOperation{collectionDone: done, capturing: true}
			case "publication-unknown":
				record.process = &connectorProcessOperation{collectionDone: done, publishAttempted: true}
				want = "operation_unknown"
			case "collector-missing":
				record.process = &connectorProcessOperation{}
				want = "operation_unknown"
			case "frozen":
				s.mutations.fixture().State().Frozen, want = true, "unavailable"
			case "draining":
				s.mutations.fixture().State().Draining, want = true, "unavailable"
			case "unqualified":
				s.mutations.dependencies.digester, want = nil, "unavailable"
			case "shared-authority-unknown":
				s.sessionFixture().WrapTransport(func(transport port.ConnectorTransport) port.ConnectorTransport {
					return recoveryClosingEndpoint{connectorEndpoint: transport, after: func() { s.root.unknown = true }}
				})
				want = "authority_unknown"
			}
			s.mutations.fixture().Records()["original"] = record
			in, disposition := closeRecoveryFixture(t, s, in)
			if disposition != want {
				t.Fatalf("disposition %s, want %s", disposition, want)
			}
			if out, err := s.Open(context.Background(), "recovery-refused", in); err == nil || out != nil || access.publications != 1 || s.slotNow() != nil || s.mutations.fixture().State().Reserved {
				t.Fatal("unsettled recovery admitted or leaked reservation", out, err)
			}
			if !s.sessionFixture().Closed().Consumed || s.mutations.fixture().Records()["original"] != record {
				t.Fatal("refusal lost original state or consumption")
			}
			// Test-only repaired facts cannot restore the consumed automatic attempt.
			record.pending, record.settled, record.process = false, true, nil
			s.root.unknown = false
			if out, err := s.Open(context.Background(), "recovery-retry", in); err == nil || out != nil || access.publications != 1 {
				t.Fatal("refused recovery retried")
			}
		})
	}
}

func TestConnectorRecoveryExactOriginAndCurrentConsent(t *testing.T) {
	for _, mode := range []string{"profile", "backend", "build", "runtime", "origin-generation", "changed-generation", "same-runtime", "publication", "current-generation", "current-owner", "current-computer", "current-profile", "current-backend", "revoke", "replaced-ledger"} {
		t.Run(mode, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			in, _ = closeRecoveryFixture(t, s, in)
			switch mode {
			case "profile":
				in.RecoveryFrom.ProfileId = "foreign"
			case "backend":
				in.RecoveryFrom.BackendGeneration = "foreign"
			case "build":
				in.RecoveryFrom.BuildId = "foreign"
			case "runtime":
				in.RecoveryFrom.RuntimeId = "foreign"
			case "origin-generation":
				in.RecoveryFrom.ConnectorGeneration = "9007199254740992"
			case "changed-generation":
				in.ConnectorGeneration = "9007199254740994"
			case "same-runtime":
				in.RuntimeId = in.RecoveryFrom.RuntimeId
			case "publication":
				in.Publication.SettingsRevision = "9"
			case "current-generation":
				access.approval.Generation++
			case "current-owner":
				s.root.ownerID = "foreign"
			case "current-computer":
				s.root.computerID = "foreign"
			case "current-profile":
				s.root.peer.ProfileId = "foreign"
			case "current-backend":
				s.root.peer.BackendGeneration = "foreign"
			case "revoke":
				_, _ = s.root.guard.deactivate()
			case "replaced-ledger":
				deps, _, _ := chatMutationDependencies()
				s.mutations, _ = settingsMutationIngress(s.root, deps)
			}
			if out, err := s.Open(context.Background(), "recovery-refused", in); out != nil || err == nil || access.publications != 1 || !s.sessionFixture().Closed().Consumed {
				t.Fatal("crossed recovery admitted or left reusable", out, err)
			}
		})
	}
}

func TestConnectorRecoveryRechecksLedgerAfterClose(t *testing.T) {
	s, access, _, _, in := connectorMutationFixture(t)
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" {
		t.Fatal(disposition)
	}
	// An actual Settings admission follows Close; its effect is held in flight.
	depsNative := s.mutations.dependencies.native.(*chatMutationNative)
	entered, release := make(chan struct{}), make(chan struct{})
	depsNative.after = func() { close(entered); <-release }
	edit := recoverySettingsEdit(in)
	done := make(chan error, 1)
	go func() { _, err := s.mutations.edit(context.Background(), "raced-settings", edit); done <- err }()
	<-entered
	out, err := s.Open(context.Background(), "recovery-refused", in)
	close(release)
	mutationErr := <-done
	if out != nil || err == nil || mutationErr != nil || access.publications != 1 || s.mutations.fixture().State().Frozen {
		t.Fatal("Close snapshot authorized a later pending ledger", out, err, mutationErr)
	}
}

func recoverySettingsEdit(in wire.ComputerConnectorOpen) wire.ComputerSettingsEditRequest {
	return wire.ComputerSettingsEditRequest{Publication: in.Publication, WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: strings.Repeat("b", 64), Edits: []wire.ComputerTextEdit{{OldText: "old", NewText: "new"}}}
}

func TestConnectorRecoveryReservationRefusesConcurrentAdmissions(t *testing.T) {
	s, journal, child, in := processWireFixture(t)
	originalSlot := s.slotNow()
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" {
		t.Fatal(disposition)
	}
	start := s.start
	entered, release := make(chan struct{}), make(chan struct{})
	s.start = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		if !s.mutations.fixture().TryLock() {
			return nil, errors.New("endpoint IO under ledger mutex")
		}
		s.mutations.fixture().Gate().Unlock()
		close(entered)
		<-release
		return start(ctx, binding, methods)
	}
	done := make(chan error, 1)
	go func() { _, err := s.Open(context.Background(), "recovery-open", in); done <- err }()
	<-entered
	// Both original and newly constructing slots must honor the same ledger gate.
	for _, slot := range []*connectorSlot{originalSlot, s.slotNow()} {
		if out, err := s.mutate(context.Background(), slot, "raced-mutation", "call", connectorWriteFixture()); out != nil || err == nil {
			t.Error("mutation crossed recovery reservation")
		}
		if out, err := s.startProcess(context.Background(), slot, "raced-process", "call", child.selectLaunch); out != nil || err == nil {
			t.Error("process crossed recovery reservation")
		}
	}
	editDone := make(chan error, 1)
	go func() {
		_, err := s.mutations.edit(context.Background(), "raced-settings", recoverySettingsEdit(in))
		editDone <- err
	}()
	select {
	case err := <-editDone:
		if err == nil {
			t.Error("Settings crossed recovery reservation")
		}
	case <-time.After(time.Second):
		t.Error("Settings waited on publication IO instead of refusing reservation")
	}
	close(release)
	if err := <-done; err != nil || s.mutations.fixture().State().Reserved || len(s.mutations.fixture().Records()) != 0 || journal.reserves != 0 || child.spawns != 0 {
		t.Fatal("reservation leaked or racing effect admitted", err)
	}
}

func TestConnectorRecoveryRevokeRaceNeverDisclosesEndpoint(t *testing.T) {
	for _, stage := range []string{"before-endpoint", "during-endpoint"} {
		t.Run(stage, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			in, _ = closeRecoveryFixture(t, s, in)
			starts := 0
			start := s.start
			s.start = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
				starts++
				_, _ = s.root.guard.deactivate()
				return start(ctx, binding, methods)
			}
			if stage == "before-endpoint" {
				access.afterAdmit = func() { _, _ = s.root.guard.deactivate() }
			}
			out, err := s.Open(context.Background(), "recovery-open", in)
			if out != nil || err == nil || s.mutations.fixture().State().Reserved || !s.sessionFixture().Closed().Consumed || s.slotNow() == nil || !s.slotNow().StartupUncertain() ||
				(stage == "before-endpoint" && starts != 0) {
				t.Fatal("late revoke disclosed or reset publication uncertainty", out, err)
			}
			if _, err := s.Open(context.Background(), "recovery-retry", in); err == nil || access.publications != 2 {
				t.Fatal("revoked recovery retried")
			}
		})
	}
}

func TestConnectorRecoveryMissingLedgerKeepsManualReadRejoin(t *testing.T) {
	s, access, _, _, in := newConnectorFixture(t)
	if _, err := s.Open(context.Background(), "open", in); err != nil {
		t.Fatal(err)
	}
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "unavailable" {
		t.Fatal("missing ledger treated as settled", disposition)
	}
	if out, err := s.Open(context.Background(), "automatic", in); out != nil || err == nil || access.publications != 1 {
		t.Fatal("missing ledger admitted automatic recovery")
	}
	in.RecoveryFrom = nil
	out, err := s.Open(context.Background(), "manual", in)
	if err != nil || out == nil || connectorListFixture(t, s, out).Status != "ok" || access.publications != 2 {
		t.Fatal("missing ledger blocked ordinary manual read rejoin", out, err)
	}
}

func TestConnectorRecoveryRunningAndCancelUnknownOriginalOwners(t *testing.T) {
	for _, unknownCancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "cancel-unknown"}[unknownCancel], func(t *testing.T) {
			s, journal, child, in := processWireFixture(t)
			started := processWireStarted(t, s)
			if unknownCancel {
				child.cancelErr = errors.New("lost original control ACK")
				if out, err := s.cancelProcess(context.Background(), s.slotNow(), "cancel-original", started.OperationId, started.Handle); out != nil || err == nil {
					t.Fatal("fixture did not retain cancel UNKNOWN")
				}
			}
			record := s.mutations.fixture().Records()[started.OperationId]
			in, disposition := closeRecoveryFixture(t, s, in)
			want := "pending_operation"
			if unknownCancel {
				want = "operation_unknown"
			}
			if disposition != want {
				t.Fatal("actual original process disposition", disposition)
			}
			if out, err := s.Open(context.Background(), "automatic", in); out != nil || err == nil || s.mutations.fixture().Records()[started.OperationId] != record || child.spawns != 1 || journal.reserves != 1 || child.cancels != map[bool]int{false: 0, true: 1}[unknownCancel] {
				t.Fatal("blocked recovery changed original child/control")
			}
			in.RecoveryFrom = nil
			if _, err := s.Open(context.Background(), "manual", in); err != nil {
				t.Fatal("manual retained observation blocked", err)
			}
			out, err := s.observeProcess(context.Background(), s.slotNow(), started.OperationId, processct.ReadRequest{Handle: started.Handle})
			if unknownCancel && (out != nil || err == nil) || !unknownCancel && (err != nil || out == nil || out.State != processct.Running) {
				t.Fatal("manual rejoin lost original observation classification", out, err)
			}
		})
	}
}

// A recovery Open consumes its closed origin as soon as it is admitted, before
// any other check, and every new admitted attempt retires the origin's owner
// stop presentation. A refusal at admission entry consumes and retires
// nothing. A refusal at the reservation or at the first ledger recheck comes
// after the claim and the attempt window; it publishes nothing and releases
// the reservation. The probe log pins the owner approval reads made.
func TestConnectorRecoveryRefusalsBeforePublicationConsumeExactly(t *testing.T) {
	for _, test := range []struct {
		name                                  string
		setup                                 func(s *computerConnector, p *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context
		consumed, retired, claimed, attempted bool
		log                                   []string
	}{
		{name: "ended context", setup: func(*computerConnector, *connectorOpenProbe, *wire.ComputerConnectorOpen) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}},
		{name: "origin mismatch", setup: func(_ *computerConnector, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			in.RecoveryFrom.RuntimeId = "foreign"
			return context.Background()
		}, consumed: true, retired: true},
		{name: "request guard", setup: func(_ *computerConnector, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			challenge, root := strings.Repeat("c", 64), "private/tmp/lifecycle"
			in.ChallengeSha256, in.LifecycleRoot = &challenge, &root
			return context.Background()
		}, consumed: true, retired: true},
		{name: "reservation", setup: func(s *computerConnector, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			connectorPendLedger(s)
			return context.Background()
		}, consumed: true, retired: true, claimed: true, attempted: true, log: []string{"approval", "approval", "approval"}},
		{name: "first ledger recheck", setup: func(s *computerConnector, p *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			p.onApproval = func() {
				if connectorRecoveryReserved(s) {
					p.onApproval = nil
					connectorPendLedger(s)
				}
			}
			return context.Background()
		}, consumed: true, retired: true, claimed: true, attempted: true, log: []string{"approval", "approval", "approval", "approval"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			in, disposition := closeRecoveryFixture(t, s, in)
			if disposition != "settled" {
				t.Fatal(disposition)
			}
			s.sessionFixture().Closed().OwnerStopped = true
			p := probeConnectorOpen(s, access)
			retry := in
			out, err := s.Open(test.setup(s, p, &in), "recovery-refused", in)
			if out != nil || !connectorStoreUnavailable(err) || hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
				t.Fatal("recovery refusal changed class", out, err)
			}
			if log := p.take(); !slices.Equal(log, test.log) {
				t.Fatalf("effects %v, want %v", log, test.log)
			}
			closed := s.sessionFixture().Closed()
			if access.publications != 1 || s.slotNow() != nil || connectorRecoveryReserved(s) || closed.Consumed != test.consumed || closed.OwnerStopped == test.retired ||
				(s.root.claims().State("recovery-refused") != fence.Absent) != test.claimed || (s.sessionFixture().RecentOpens() == 2) != test.attempted {
				t.Fatal("recovery refusal consumed, claimed or published the wrong things", access.publications, closed.Consumed, closed.OwnerStopped, s.sessionFixture().RecentOpens())
			}
			s.mutations.fixture().Gate().Lock()
			delete(s.mutations.fixture().Records(), "raced-pending")
			s.mutations.fixture().Gate().Unlock()
			out, err = s.Open(context.Background(), "recovery-retry", retry)
			if test.consumed != (err != nil) || access.publications != map[bool]int{false: 2, true: 1}[test.consumed] {
				t.Fatal("the origin's one recovery attempt was not kept exactly", out, err)
			}
		})
	}
}

// A manual Open retires the closed origin only after every check before its
// slot is installed, and before its first possible publication: a manual Open
// refused earlier, even after its claim, keeps the origin.
func TestConnectorRecoveryManualOpenForgetsTheOriginBeforePublication(t *testing.T) {
	s, access, _, _, in := connectorMutationFixture(t)
	in, _ = closeRecoveryFixture(t, s, in)
	manual := in
	manual.RecoveryFrom = nil
	zero := manual
	zero.ConnectorGeneration = "0"
	if out, err := s.Open(context.Background(), "manual-zero", zero); out != nil || err == nil || s.sessionFixture().Closed() == nil {
		t.Fatal("a manual Open refused at its generation forgot the origin", err)
	}
	now := access.clock.now
	access.clock.now = access.approval.ExpiresAt.Add(time.Second)
	if out, err := s.Open(context.Background(), "manual-expired", manual); out != nil || err == nil || s.sessionFixture().Closed() == nil {
		t.Fatal("a manual Open refused at its owner constructor forgot the origin", err)
	}
	access.clock.now = now
	access.lost = true
	kept := true
	access.onPublish = func(port.ConnectorLaunch) { kept = s.sessionFixture().Closed() != nil }
	if out, err := s.Open(context.Background(), "manual-lost", manual); out != nil || err == nil || kept || s.sessionFixture().Closed() != nil || access.publications != 2 {
		t.Fatal("a manual Open did not forget the origin before its publication", err, kept)
	}
}

// An Open request that fails the wire schema is refused before the
// connector admission. Through the open handler, as before the session move,
// it is an invalid request that leaves the closed origin, its owner stop
// presentation, the operation claim and the attempt window unchanged. A
// direct caller is now refused at the same point: it no longer consumes the
// recovery origin or retires the presentation (the documented timing
// difference of the move).
func TestConnectorOpenInvalidRequestChangesNothing(t *testing.T) {
	s, access, _, _, in := connectorMutationFixture(t)
	in, _ = closeRecoveryFixture(t, s, in)
	s.sessionFixture().Closed().OwnerStopped = true
	invalid := in
	invalid.LaunchDigest = "not a digest"
	if desktop.ValidateValue("ComputerConnectorOpen", invalid) == nil {
		t.Fatal("the fixture request is wire-valid")
	}
	body, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	unchanged := func(operation string) {
		t.Helper()
		closed := s.sessionFixture().Closed()
		if closed == nil || closed.Consumed || !closed.OwnerStopped || s.root.claims().State(operation) != fence.Absent ||
			s.sessionFixture().RecentOpens() != 1 || access.publications != 1 || s.slotNow() != nil || connectorRecoveryReserved(s) {
			t.Fatal("an invalid Open changed connector state", operation, closed, s.sessionFixture().RecentOpens(), access.publications)
		}
	}
	out, err := s.Methods()["computer.connector.open"].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: "invalid-open", Body: body})
	if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" {
		t.Fatal("handler outcome", out, err)
	}
	unchanged("invalid-open")
	if opened, err := s.Open(context.Background(), "invalid-direct", invalid); opened != nil || !connectorStoreUnavailable(err) {
		t.Fatal("direct outcome", opened, err)
	}
	unchanged("invalid-direct")
	if _, err = s.Open(context.Background(), "recovered", in); err != nil {
		t.Fatal("the origin did not survive the invalid requests", err)
	}
}

// settingsEditWaitsInRefresh reports whether a goroutine is blocked on a
// mutex inside the approval refresh a Settings edit called after its early
// exclusion check, before its ledger recheck.
func settingsEditWaitsInRefresh() bool {
	buffer := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buffer, true)
		if n < len(buffer) {
			buffer = buffer[:n]
			break
		}
		buffer = make([]byte, 2*len(buffer))
	}
	for _, g := range strings.Split(string(buffer), "\n\n") {
		header, _, _ := strings.Cut(g, "\n")
		if (strings.Contains(header, "[sync.Mutex.Lock") || strings.Contains(header, "[semacquire")) &&
			strings.Contains(g, "(*ComputerIngress).refreshApproval(") && strings.Contains(g, "(*SettingsMutationIngress).edit(") {
			return true
		}
	}
	return false
}

type settingsEditOutcome struct {
	out *wire.ComputerSettingsMutationResponse
	err error
}

// pauseSettingsEditInRefresh starts an edit while the test holds the root
// publication lock, as a recovery Open holds it when it reserves, and returns
// once the edit has passed its early check and waits inside its approval
// refresh. The caller releases the lock.
func pauseSettingsEditInRefresh(t *testing.T, s *computerConnector, ctx context.Context, operation string, in wire.ComputerSettingsEditRequest) <-chan settingsEditOutcome {
	t.Helper()
	done := make(chan settingsEditOutcome, 1)
	s.root.effects.Lock()
	go func() {
		out, err := s.mutations.edit(ctx, operation, in)
		done <- settingsEditOutcome{out, err}
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !settingsEditWaitsInRefresh() {
		select {
		case r := <-done:
			s.root.effects.Unlock()
			t.Fatal("edit finished while the root publication lock was held", r.out, r.err)
		default:
		}
		if time.Now().After(deadline) {
			s.root.effects.Unlock()
			t.Fatal("edit never waited inside its approval refresh")
		}
		runtime.Gosched()
	}
	return done
}

func recoveryOrigin(t *testing.T, s *computerConnector) port.ConnectorRecoveryOrigin {
	t.Helper()
	closed := s.sessionFixture().Closed()
	if closed == nil {
		t.Fatal("no closed origin")
	}
	return closed.Recovery()
}

// R11, edit first. An edit passed its early exclusion check, then a recovery
// Open reserved the settled ledger, then the edit reached its admission: the
// edit is refused at the recheck with no record, claim or effect, the
// reservation stands, and nothing of the refused attempt outlives it.
func TestConnectorRecoveryReservedAfterSettingsEarlyCheckRefusesEdit(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" {
		t.Fatal(disposition)
	}
	origin := recoveryOrigin(t, s)
	claims := operationClaims(s.root)
	done := pauseSettingsEditInRefresh(t, s, context.Background(), "paused-edit", recoverySettingsEdit(in))
	reserveErr := s.ReserveRecovery(context.Background(), origin)
	s.root.effects.Unlock()
	edit := <-done
	if reserveErr != nil {
		t.Fatal("recovery could not reserve a settled ledger", reserveErr)
	}
	if edit.out != nil || edit.err == nil || edit.err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("edit crossed a recovery reservation taken after its early check", edit.out, edit.err)
	}
	if ledgerSize(s.mutations) != 0 || operationClaimed(s.root, "paused-edit") || operationClaims(s.root) != claims ||
		journal.admits != 0 || native.calls != 0 || !ledgerRecoveryReserved(s.mutations) {
		t.Fatal("refused edit recorded, claimed, reached an effect or released the reservation")
	}
	if err := s.CheckRecovery(context.Background(), origin); err != nil {
		t.Fatal("refused edit unsettled the reserved ledger", err)
	}
	s.mutations.ReleaseRecovery()
	if out, err := s.mutations.edit(context.Background(), "after-release", recoverySettingsEdit(in)); err != nil || out == nil || out.Phase != "completed" {
		t.Fatal("released reservation still refused a fresh edit", out, err)
	}
}

// R11, recovery after an admitted edit. While an admitted edit is pending,
// after its claim and before its effect, recovery cannot reserve the ledger
// and holds nothing; the edit completes with one effect, and only then can
// the settled ledger be reserved.
func TestConnectorRecoveryRefusesReservationWhileSettingsEditPending(t *testing.T) {
	s, _, journal, native, in := connectorMutationFixture(t)
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" {
		t.Fatal(disposition)
	}
	origin := recoveryOrigin(t, s)
	entered, release := make(chan struct{}), make(chan struct{})
	journal.beforeAdmit = func() {
		journal.beforeAdmit = nil
		close(entered)
		<-release
	}
	done := make(chan settingsEditOutcome, 1)
	go func() {
		out, err := s.mutations.edit(context.Background(), "pending-edit", recoverySettingsEdit(in))
		done <- settingsEditOutcome{out, err}
	}()
	<-entered
	record, ok := ledgerRecord(s.mutations, "pending-edit")
	reserveErr := s.ReserveRecovery(context.Background(), origin)
	reserved := ledgerRecoveryReserved(s.mutations)
	close(release)
	edit := <-done
	if !ok || !record.pending || !operationClaimed(s.root, "pending-edit") {
		t.Fatal("edit was not admitted and claimed before its effect")
	}
	if reserveErr == nil || reserved {
		t.Fatal("recovery reserved a ledger with a pending edit")
	}
	if edit.err != nil || edit.out == nil || edit.out.Phase != "completed" || journal.admits != 1 || native.calls != 1 {
		t.Fatal("refused recovery disturbed the admitted edit", edit.out, edit.err)
	}
	if record, ok = ledgerRecord(s.mutations, "pending-edit"); !ok || record.pending || !record.settled {
		t.Fatal("completed edit did not settle its record")
	}
	if err := s.ReserveRecovery(context.Background(), origin); err != nil {
		t.Fatal("settled ledger refused recovery", err)
	}
	if out, err := s.mutations.edit(context.Background(), "reserved-edit", recoverySettingsEdit(in)); out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("edit crossed the later reservation", out, err)
	}
	s.mutations.ReleaseRecovery()
}

// R11, cancellation. Every terminal path of a cancelled edit leaves the ledger
// without a pending record: cancelled before admission it leaves nothing and
// consumes nothing; cancelled after its claim it leaves a terminal, unsettled
// record that refuses recovery and the ID for good. A cancelled recovery Open
// releases its reservation.
func TestConnectorRecoverySettingsCancellationLeavesNoPendingRecord(t *testing.T) {
	type expect struct {
		recorded, settled, effect bool
		reserve                   bool // recovery can reserve the ledger afterwards
	}
	for _, test := range []struct {
		name string
		want expect
	}{
		{"before admission", expect{reserve: true}},
		{"after claim", expect{recorded: true, settled: false, reserve: false}},
		{"during effect", expect{recorded: true, settled: false, effect: true, reserve: false}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, journal, native, in := connectorMutationFixture(t)
			in, disposition := closeRecoveryFixture(t, s, in)
			if disposition != "settled" {
				t.Fatal(disposition)
			}
			origin := recoveryOrigin(t, s)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var edit settingsEditOutcome
			switch test.name {
			case "before admission":
				done := pauseSettingsEditInRefresh(t, s, ctx, "cancelled-edit", recoverySettingsEdit(in))
				cancel()
				s.root.effects.Unlock()
				edit = <-done
			case "after claim":
				journal.beforeAdmit = func() { journal.beforeAdmit = nil; cancel() }
				edit.out, edit.err = s.mutations.edit(ctx, "cancelled-edit", recoverySettingsEdit(in))
			case "during effect":
				native.after = func() { native.after = nil; cancel() }
				edit.out, edit.err = s.mutations.edit(ctx, "cancelled-edit", recoverySettingsEdit(in))
			}
			if edit.err == nil || edit.out != nil {
				t.Fatal("cancelled edit disclosed a result", edit.out, edit.err)
			}
			record, recorded := ledgerRecord(s.mutations, "cancelled-edit")
			if recorded != test.want.recorded || recorded && (record.pending || record.settled != test.want.settled) {
				t.Fatalf("cancelled edit left the wrong record: recorded=%v %#v", recorded, record)
			}
			if operationClaimed(s.root, "cancelled-edit") != test.want.recorded || (native.calls == 1) != test.want.effect || native.calls > 1 {
				t.Fatal("cancelled edit claimed or reached an effect", native.calls)
			}
			if err := s.ReserveRecovery(context.Background(), origin); (err == nil) != test.want.reserve {
				t.Fatal("recovery reservation after cancellation", err)
			}
			if test.want.reserve {
				s.mutations.ReleaseRecovery()
			}
			// Refused before admission, the ID was never consumed; once
			// admitted, it never regains an attempt.
			out, err := s.mutations.edit(context.Background(), "cancelled-edit", recoverySettingsEdit(in))
			if test.want.recorded && (out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed") ||
				!test.want.recorded && (err != nil || out == nil || out.Phase != "completed" || native.calls != 1) {
				t.Fatal("repeat after cancellation", out, err)
			}
			if native.calls > 1 || ledgerRecoveryReserved(s.mutations) {
				t.Fatal("repeat replayed the effect or reservation leaked")
			}
		})
	}
	t.Run("recovery open", func(t *testing.T) {
		s, _, journal, native, in := connectorMutationFixture(t)
		in, disposition := closeRecoveryFixture(t, s, in)
		if disposition != "settled" {
			t.Fatal(disposition)
		}
		start := s.start
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		entered := make(chan bool, 1)
		s.start = func(startCtx context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
			entered <- ledgerRecoveryReserved(s.mutations)
			cancel()
			return start(startCtx, binding, methods)
		}
		out, err := s.Open(ctx, "cancelled-recovery", in)
		if !<-entered {
			t.Fatal("recovery Open started its endpoint without the reservation")
		}
		if out != nil || err == nil {
			t.Fatal("cancelled recovery Open disclosed an endpoint", out, err)
		}
		if ledgerRecoveryReserved(s.mutations) || ledgerSize(s.mutations) != 0 {
			t.Fatal("cancelled recovery Open kept its reservation or changed the ledger")
		}
		if out, err := s.mutations.edit(context.Background(), "after-cancelled-recovery", recoverySettingsEdit(in)); err != nil || out == nil || out.Phase != "completed" || journal.admits != 1 || native.calls != 1 {
			t.Fatal("released reservation still refused a fresh edit", out, err)
		}
	})
}
