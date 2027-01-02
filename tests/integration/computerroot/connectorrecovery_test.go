package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Real existing root, connector and ledger owners; injected journals, endpoint,
// workspace and process doubles only. No native/host/client closure qualification.
// healthStoppedQuery is the owner-stopped health query of the endpoint's
// current slot.
func healthStoppedQuery(t *testing.T, s *computerConnector) wire.ComputerConnectorHealthRequest {
	t.Helper()
	binding := connectorEndpointOf(t, s).current(t).Endpoint.Binding
	return wire.ComputerConnectorHealthRequest{
		Binding:            binding,
		ExpectedInstanceId: binding.RuntimeId,
	}
}

func closeRecoveryFixture(t *testing.T, s *computerConnector, in wire.ComputerConnectorOpen) (wire.ComputerConnectorOpen, string) {
	t.Helper()
	return closeRecoveryFixtureFor(t, s, in, nil)
}

// sameAttempt reports whether the record of operation is there and holds the
// attempt which record showed.
func sameAttempt(s *SettingsMutationIngress, operation string, record ledgerOperation) bool {
	kept, ok := ledgerRecord(s, operation)
	return ok && (record.Mutation != nil || record.Process != nil) && kept.Mutation == record.Mutation && kept.Process == record.Process
}

// closeRecoveryFixtureFor is closeRecoveryFixture with the Close's reason; an
// owner_stop Close leaves an origin that answers owner-stopped health.
func closeRecoveryFixtureFor(t *testing.T, s *computerConnector, in wire.ComputerConnectorOpen, reason *string) (wire.ComputerConnectorOpen, string) {
	t.Helper()
	closed, err := s.Close(context.Background(), "recovery-close", wire.ComputerConnectorClose{
		Binding: connectorEndpointOf(t, s).current(t).Endpoint.Binding,
		Reason:  reason,
	})
	if err != nil || closed == nil || !closed.Closed || closed.Recovery == nil || envelope.ValidateValue("ComputerConnectorClosed", closed) != nil {
		t.Fatal("missing successful Close disposition", closed, err)
	}
	connectorEndpointOf(t, s).live = false
	in.RecoveryFrom = &closed.Binding
	in.RuntimeId = "recovery-runtime"
	in.ConnectorGeneration = closed.Binding.ConnectorGeneration
	return in, *closed.Recovery
}

// closeForgottenFixture is closeRecoveryFixture whose released participant is no
// longer live, so that the recovery Open publishes a new one.
func closeForgottenFixture(t *testing.T, s *computerConnector, access *connectorJournalFixture, in wire.ComputerConnectorOpen) wire.ComputerConnectorOpen {
	t.Helper()
	participant := connectorEndpointOf(t, s).current(t).Execution.ParticipantId
	in, _ = closeRecoveryFixture(t, s, in)
	access.Grants.RevokeParticipant(participant)
	return in
}

func TestConnectorRecoverySettledExactReopenRetainsOriginal(t *testing.T) {
	s, access, journal, native, in := connectorMutationFixture(t)
	original := connectorEndpointOf(t, s).current(t).Endpoint.Binding
	first, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "original-call", connectorWriteFixture())
	if err != nil {
		t.Fatal(err)
	}
	record, _ := ledgerRecord(s.mutations(), "original")
	in, disposition := closeRecoveryFixture(t, s, in)
	// The closed origin keeps the original binding and publication: the
	// recovery Open below names both exactly, and an Open naming another is
	// refused (TestConnectorRecoveryExactOriginAndCurrentConsent).
	if disposition != "settled" || ledgerState(s.mutations()).Frozen || *in.RecoveryFrom != original {
		t.Fatal("Close changed owner provenance or froze ledger", disposition)
	}
	out := connectorOpen(t, s, "recovery-open", in)
	if out.Endpoint.Binding.RuntimeId != in.RuntimeId || out.Endpoint.Binding.ConnectorGeneration != original.ConnectorGeneration ||
		access.publications != 1 || ledgerState(s.mutations()).Reserved != "" {
		t.Fatal("exact settled recovery failed", out)
	}
	observed, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	})
	if err != nil || observed == nil || observed.Origin != first.Origin || observed.Receipt.AfterSHA256 != first.Receipt.AfterSHA256 ||
		!sameAttempt(s.mutations(), "original", record) || journal.admits != 1 || native.calls != 1 {
		t.Fatal("recovery replaced or replayed original result", observed, err)
	}
	// The recovered slot's own Close leaves a new closed origin, so the replay
	// of the first origin is refused as a recovery of another origin. It
	// still publishes nothing and runs nothing again. The session test
	// TestOpenRecoveryConsumesTheOriginBeforeAnyRefusal pins the refusal of
	// a consumed origin that is still the closed one.
	connectorClose(t, s)
	if _, err := s.Open(context.Background(), "recovery-replay", in); err == nil || access.publications != 1 ||
		!sameAttempt(s.mutations(), "original", record) || journal.admits != 1 || native.calls != 1 {
		t.Fatal("same origin replayed")
	}
}

func TestConnectorRecoveryUnknownMutationRetainsManualObservation(t *testing.T) {
	s, access, journal, native, in := connectorMutationFixture(t)
	journal.saveFault = "after"
	if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "original", "call", connectorWriteFixture()); err != nil || out == nil || out.Publication != "memory_only" {
		t.Fatal("fixture did not lose durable publication ACK", out, err)
	}
	record, _ := ledgerRecord(s.mutations(), "original")
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "operation_unknown" {
		t.Fatal("saved bytes upgraded original uncertainty", disposition)
	}
	if out, err := s.Open(context.Background(), "automatic", in); out != nil || err == nil || access.publications != 1 {
		t.Fatal("unknown mutation admitted automatic recovery")
	}
	in.RecoveryFrom = nil
	connectorOpen(t, s, "manual", in)
	out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "original", mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	})
	if err != nil || out == nil || out.Publication != "memory_only" || !sameAttempt(s.mutations(), "original", record) || ledgerSettled(s.mutations(), "original") || journal.admits != 1 || native.calls != 1 || journal.loads != 0 {
		t.Fatal("manual observation reset unknown mutation", out, err)
	}
}

func TestConnectorRecoverySettledProcessRetainsResultAndBlocksControl(t *testing.T) {
	s, journal, child, in := processWireFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	started := processWireStarted(t, s)
	originalSlot := connectorSlotHandle(t, s)
	child.terminal = true
	collectionDone := processCollectionDone(s, started.OperationId)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	// Once its output is released nothing else writes the attempt.
	awaitProcessReleased(t, s, started.OperationId)
	record, _ := ledgerRecord(s.mutations(), started.OperationId)
	original := record.Process
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" || original.Publication() != publisher.digest {
		t.Fatal("known process result did not settle Close", disposition)
	}
	start := s.Dial
	entered, release := make(chan struct{}), make(chan struct{})
	s.Dial = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		close(entered)
		<-release
		return start(ctx, binding, methods)
	}
	type openResult struct {
		out *wire.ComputerConnectorOpened
		err error
	}
	done := make(chan openResult, 1)
	go func() { out, err := s.Open(context.Background(), "automatic", in); done <- openResult{out, err} }()
	<-entered
	if out, err := s.cancelProcess(context.Background(), originalSlot, "reserved-cancel", started.OperationId, started.Handle); out != nil || err == nil ||
		original.Process().Busy || original.Process().Unknown || operationClaimed(s.root, "reserved-cancel") {
		t.Error("control entered during recovery reservation", out, err)
	}
	close(release)
	opened := <-done
	if opened.err != nil {
		t.Fatal(opened.err)
	}
	connectorEndpointOf(t, s).keep(t, s, in, opened.out)
	out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), started.OperationId, processWindow{Handle: started.Handle})
	if err != nil || out == nil || out.State != process.Terminal || string(out.Observation.Stdout) != "saved" ||
		!sameAttempt(s.mutations(), started.OperationId, record) || record.Process != original || publisher.publishes != 1 || journal.reserves != 1 || child.spawns != 1 || child.cancels != 0 {
		t.Fatal("recovery changed original process result/control", out, err)
	}
}

// holdCancel leaves a cancel of the running command waiting for its
// acknowledgement until the test ends.
func holdCancel(t *testing.T) func(*computerConnector, *processWireNative, *connectorProcessPublisherDouble) {
	return func(s *computerConnector, n *processWireNative, _ *connectorProcessPublisherDouble) {
		entered, proceed := make(chan struct{}), make(chan struct{})
		n.cancelIO = func() { close(entered); <-proceed }
		slot := connectorSlotHandle(t, s)
		finished := beside(func() error {
			_, err := s.cancelProcess(context.Background(), slot, "cancel-held", "wire-process", "retained-child")
			return err
		})
		t.Cleanup(func() {
			close(proceed)
			awaitEnded(t, finished)
		})
		awaitHeld(t, entered, finished)
	}
}

// holdCapture leaves the capture of the completed command waiting for its
// first terminal read until the test ends.
func holdCapture(t *testing.T) func(*computerConnector, *processWireNative, *connectorProcessPublisherDouble) {
	return func(s *computerConnector, n *processWireNative, _ *connectorProcessPublisherDouble) {
		entered, proceed := make(chan struct{}), make(chan struct{})
		n.afterRead = sync.OnceFunc(func() { close(entered); <-proceed })
		n.terminal = true
		done := processCollectionDone(s, "wire-process")
		close(n.completed)
		finished := beside(func() error { <-done; return nil })
		t.Cleanup(func() {
			close(proceed)
			awaitEnded(t, finished)
		})
		awaitHeld(t, entered, finished)
	}
}

// repairableRecords is the ledger of a recovery which, once repaired, answers
// as a settled one and takes every reservation.
type repairableRecords struct {
	writecap.Records
	repaired bool
}

func (r *repairableRecords) RecoveryDisposition(ctx context.Context, arg repoport.RecoveryDispositionParams) (ledger.Disposition, error) {
	if r.repaired {
		return ledger.SettledLedger, nil
	}
	return r.Records.RecoveryDisposition(ctx, arg)
}

func (r *repairableRecords) ReserveRecovery(ctx context.Context, client identity.Client) (bool, error) {
	if r.repaired {
		return true, nil
	}
	return r.Records.ReserveRecovery(ctx, client)
}

func TestConnectorRecoveryBlockedLedgerConsumesAttempt(t *testing.T) {
	for _, mode := range []string{"pending", "unknown", "running", "cancelling", "cancel-unknown", "collection-error", "capturing", "publication-unknown", "collector-missing", "frozen", "draining", "unqualified", "shared-authority-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			// The close and the recovery reach the ledger through the composition's
			// writer, which here can later answer as a settled ledger.
			blocked := &repairableRecords{Records: s.mutations().Capability}
			s.root.records = blocked
			var attempt *commandcap.Attempt
			want := "pending_operation"
			switch mode {
			case "pending":
			case "unknown":
				want = "operation_unknown"
			case "running":
				attempt = processAttempt(t, func(*computerConnector, *processWireNative, *connectorProcessPublisherDouble) {})
			case "cancelling":
				attempt = processAttempt(t, holdCancel(t))
			case "cancel-unknown":
				attempt = processAttempt(t, func(s *computerConnector, n *processWireNative, _ *connectorProcessPublisherDouble) {
					n.cancelErr = errors.New("lost original control ACK")
					if out, err := s.cancelProcess(context.Background(), connectorSlotHandle(t, s), "cancel-original", "wire-process", "retained-child"); out != nil || err == nil {
						t.Fatal("fixture did not retain cancel UNKNOWN")
					}
				})
				want = "operation_unknown"
			case "collection-error":
				attempt = processAttempt(t, func(s *computerConnector, n *processWireNative, _ *connectorProcessPublisherDouble) {
					n.completionErr = errors.New("lost collection")
					done := processCollectionDone(s, "wire-process")
					close(n.completed)
					awaitProcessCollectionDone(t, done)
				})
				want = "operation_unknown"
			case "capturing":
				attempt = processAttempt(t, holdCapture(t))
			case "publication-unknown":
				attempt = lostPublicationAttempt(t)
				want = "operation_unknown"
			case "collector-missing":
				attempt = new(commandcap.Attempt)
				want = "operation_unknown"
			case "frozen":
				want = "unavailable"
			case "draining":
				want = "unavailable"
			case "unqualified":
				s.mutations().dependencies.Digester, want = nil, "unavailable"
			case "shared-authority-unknown":
				connectorEndpointOf(t, s).afterClose = func() { s.root.rootState().Cross() }
				want = "authority_unknown"
			}
			switch {
			case mode == "pending":
				pendEdit(s.mutations(), "original")
			case mode == "unknown":
				endEdit(s.mutations(), "original", ledger.Outcome{})
			case attempt != nil:
				endAttempt(commandsLedger(s.mutations()), "original", attempt, settled)
			default:
				endEdit(s.mutations(), "original", settled)
			}
			switch mode {
			case "frozen":
				if err := s.mutations().freezeForRetirement(); err != nil {
					t.Fatal(err)
				}
			case "draining":
				editLedgerState(s.mutations(), func(v *ledger.State) { v.Draining = true })
			}
			record, _ := ledgerRecord(s.mutations(), "original")
			in, disposition := closeRecoveryFixture(t, s, in)
			if disposition != want {
				t.Fatalf("disposition %s, want %s", disposition, want)
			}
			probe := probeConnectorClaims(t, s)
			if out, err := s.Open(context.Background(), "recovery-refused", in); err == nil || out != nil || access.publications != 1 || ledgerState(s.mutations()).Reserved != "" {
				t.Fatal("unsettled recovery admitted or leaked reservation", out, err)
			}
			if kept, ok := ledgerRecord(s.mutations(), "original"); !ok || !reflect.DeepEqual(kept, record) || kept.Process != record.Process {
				t.Fatal("refusal lost original state")
			}
			// Test-only repaired answers cannot restore the consumed automatic
			// attempt: the refused retry is what shows the consumption.
			first := len(probedClaims(s, probe))
			blocked.repaired = true
			if out, err := s.Open(context.Background(), "recovery-retry", in); err == nil || out != nil || access.publications != 1 {
				t.Fatal("refused recovery retried")
			}
			// The authority that crossed stays refused, so there only the claims
			// tell the consumed origin from a second refusal: the first Open
			// asked for its claim, and the retry ended before one.
			if asked := len(probedClaims(s, probe)); mode == "shared-authority-unknown" && (first != 1 || asked != first) {
				t.Fatal("the retry used the origin again", first, asked)
			}
		})
	}
}

func TestConnectorRecoveryExactOriginAndCurrentConsent(t *testing.T) {
	for _, mode := range []string{"profile", "backend", "build", "runtime", "origin-generation", "changed-generation", "same-runtime", "publication", "current-generation", "current-owner", "current-computer", "current-profile", "current-backend", "revoke", "replaced-ledger"} {
		t.Run(mode, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			in, _ = closeRecoveryFixture(t, s, in)
			// The exact request keeps its own origin binding: the modes write
			// through in.RecoveryFrom.
			exact := in
			from := *in.RecoveryFrom
			exact.RecoveryFrom = &from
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
				_, _ = s.root.rootState().Withdraw()
			case "replaced-ledger":
				deps, _, _ := chatMutationDependencies()
				s.root.mutations, _ = settingsMutations(s.root, deps)
			}
			if out, err := s.Open(context.Background(), "recovery-refused", in); out != nil || err == nil || access.publications != 1 {
				t.Fatal("crossed recovery admitted", out, err)
			}
			// A crossed request leaves the current consent as it was, so the
			// exact request is refused only because the origin is consumed.
			// For a changed consent the session test
			// TestOpenRecoveryConsumesTheOriginBeforeAnyRefusal pins the
			// consumption.
			if strings.HasPrefix(mode, "current-") || mode == "revoke" || mode == "replaced-ledger" {
				return
			}
			if out, err := s.Open(context.Background(), "recovery-exact", exact); out != nil || err == nil || access.publications != 1 {
				t.Fatal("crossed recovery left the origin reusable", out, err)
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
	depsNative := s.mutations().dependencies.Native.(*chatMutationNative)
	entered, release := make(chan struct{}), make(chan struct{})
	depsNative.after = func() { close(entered); <-release }
	edit := recoverySettingsEdit(in)
	done := make(chan error, 1)
	go func() { _, err := s.mutations().edit(context.Background(), "raced-settings", edit); done <- err }()
	<-entered
	out, err := s.Open(context.Background(), "recovery-refused", in)
	close(release)
	mutationErr := <-done
	if out != nil || err == nil || mutationErr != nil || access.publications != 1 || ledgerState(s.mutations()).Frozen {
		t.Fatal("Close snapshot authorized a later pending ledger", out, err, mutationErr)
	}
}

func recoverySettingsEdit(in wire.ComputerConnectorOpen) wire.ComputerSettingsEditRequest {
	return wire.ComputerSettingsEditRequest{
		Publication:    in.Publication,
		WorkspaceId:    "work",
		RelativePath:   "note.md",
		ExpectedSHA256: strings.Repeat("b", 64),
		Edits: []wire.ComputerTextEdit{{
			OldText: "old",
			NewText: "new",
		}},
	}
}

func TestConnectorRecoveryReservationRefusesConcurrentAdmissions(t *testing.T) {
	s, journal, child, in := processWireFixture(t)
	originalSlot := connectorSlotHandle(t, s)
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" {
		t.Fatal(disposition)
	}
	start := s.Dial
	entered, release := make(chan struct{}), make(chan struct{})
	s.Dial = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		if !ledgerFree(s.mutations()) {
			return nil, errors.New("endpoint IO under ledger mutex")
		}
		close(entered)
		<-release
		return start(ctx, binding, methods)
	}
	done := make(chan error, 1)
	go func() { _, err := s.Open(context.Background(), "recovery-open", in); done <- err }()
	<-entered
	// The original slot honors the ledger gate. The newly constructing slot is
	// not reachable while its Open holds the admission; the ledger gate does
	// not depend on the slot, and the operation test
	// TestRecoveryReservationBeforeAdmission pins that a reservation refuses
	// every admission.
	if out, err := s.mutate(context.Background(), originalSlot, "raced-mutation", "call", connectorWriteFixture()); out != nil || err == nil {
		t.Error("mutation crossed recovery reservation")
	}
	if out, err := s.startProcess(context.Background(), originalSlot, "raced-process", "call", child.selectLaunch); out != nil || err == nil {
		t.Error("process crossed recovery reservation")
	}
	editDone := make(chan error, 1)
	go func() {
		_, err := s.mutations().edit(context.Background(), "raced-settings", recoverySettingsEdit(in))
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
	if err := <-done; err != nil || ledgerState(s.mutations()).Reserved != "" || ledgerSize(s.mutations()) != 0 || journal.reserves != 0 || child.spawns != 0 {
		t.Fatal("reservation leaked or racing effect admitted", err)
	}
}

func TestConnectorRecoveryRevokeRaceNeverDisclosesEndpoint(t *testing.T) {
	for _, stage := range []string{"before-endpoint", "during-endpoint"} {
		t.Run(stage, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			in = closeForgottenFixture(t, s, access, in)
			starts := 0
			start := s.Dial
			s.Dial = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
				starts++
				_, _ = s.root.rootState().Withdraw()
				return start(ctx, binding, methods)
			}
			if stage == "before-endpoint" {
				access.afterAdmit = func() { _, _ = s.root.rootState().Withdraw() }
			}
			out, err := s.Open(context.Background(), "recovery-open", in)
			// The retry below is refused and publishes nothing. The session
			// tests TestOpenRecoveryConsumesTheOriginBeforeAnyRefusal and
			// TestOpenFailuresAfterPublicationAreUnknown pin the consumed
			// origin and the failed Open's startup-uncertain slot.
			if out != nil || err == nil || ledgerState(s.mutations()).Reserved != "" || (stage == "before-endpoint" && starts != 0) {
				t.Fatal("late revoke disclosed or reset publication uncertainty", out, err)
			}
			if _, err := s.Open(context.Background(), "recovery-retry", in); err == nil || access.publications != 2 {
				t.Fatal("revoked recovery retried")
			}
		})
	}
}

func TestConnectorRecoveryMissingLedgerKeepsManualReadRejoin(t *testing.T) {
	s, access, _, endpoint, in := newConnectorFixture(t)
	connectorOpen(t, s, "open", in)
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "unavailable" {
		t.Fatal("missing ledger treated as settled", disposition)
	}
	if out, err := s.Open(context.Background(), "automatic", in); out != nil || err == nil || access.publications != 1 {
		t.Fatal("missing ledger admitted automatic recovery")
	}
	in.RecoveryFrom = nil
	out, err := s.Open(context.Background(), "manual", in)
	if err != nil || out == nil || connectorListFixture(t, endpoint.methods, out).Status != "ok" || access.publications != 1 {
		t.Fatal("missing ledger blocked ordinary manual read rejoin", out, err)
	}
}

func TestConnectorRecoveryRunningAndCancelUnknownOriginalOwners(t *testing.T) {
	for _, unknownCancel := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "running",
			true:  "cancel-unknown",
		}[unknownCancel], func(t *testing.T) {
			s, journal, child, in := processWireFixture(t)
			started := processWireStarted(t, s)
			if unknownCancel {
				child.cancelErr = errors.New("lost original control ACK")
				if out, err := s.cancelProcess(context.Background(), connectorSlotHandle(t, s), "cancel-original", started.OperationId, started.Handle); out != nil || err == nil {
					t.Fatal("fixture did not retain cancel UNKNOWN")
				}
			}
			record, _ := ledgerRecord(s.mutations(), started.OperationId)
			in, disposition := closeRecoveryFixture(t, s, in)
			want := "pending_operation"
			if unknownCancel {
				want = "operation_unknown"
			}
			if disposition != want {
				t.Fatal("actual original process disposition", disposition)
			}
			if out, err := s.Open(context.Background(), "automatic", in); out != nil || err == nil || !sameAttempt(s.mutations(), started.OperationId, record) || child.spawns != 1 || journal.reserves != 1 || child.cancels != map[bool]int{
				false: 0,
				true:  1,
			}[unknownCancel] {
				t.Fatal("blocked recovery changed original child/control")
			}
			in.RecoveryFrom = nil
			connectorOpen(t, s, "manual", in)
			out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), started.OperationId, processWindow{Handle: started.Handle})
			if unknownCancel && (out != nil || err == nil) || !unknownCancel && (err != nil || out == nil || out.State != process.Running) {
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
		name     string
		setup    func(s *computerConnector, p *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context
		consumed bool
		retired  bool
		claimed  bool
		log      []string
	}{
		{
			name: "ended context",
			setup: func(*computerConnector, *connectorOpenProbe, *wire.ComputerConnectorOpen) context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
		},
		{
			name: "origin mismatch",
			setup: func(_ *computerConnector, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
				in.RecoveryFrom.RuntimeId = "foreign"
				return context.Background()
			},
			consumed: true,
			retired:  true,
		},
		{
			name: "request guard",
			setup: func(_ *computerConnector, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
				root := "private/tmp/lifecycle"
				in.LifecycleRoot = &root
				return context.Background()
			},
			consumed: true,
			retired:  true,
		},
		{
			name: "reservation",
			setup: func(s *computerConnector, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
				connectorPendLedger(s)
				return context.Background()
			},
			consumed: true,
			retired:  true,
			claimed:  true,
			log:      []string{"approval", "approval", "approval"},
		},
		{
			name: "first ledger recheck",
			setup: func(s *computerConnector, p *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
				p.onApproval = func() {
					if connectorRecoveryReserved(s) {
						p.onApproval = nil
						connectorPendLedger(s)
					}
				}
				return context.Background()
			},
			consumed: true,
			retired:  true,
			claimed:  true,
			log:      []string{"approval", "approval", "approval", "approval"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			stopped := healthStoppedQuery(t, s)
			reason := "owner_stop"
			in, disposition := closeRecoveryFixtureFor(t, s, in, &reason)
			if disposition != "settled" {
				t.Fatal(disposition)
			}
			if got := healthRead(t, s, stopped); got.State != "stopped" {
				t.Fatal("the owner-stopped origin did not answer stopped", got)
			}
			p := probeConnectorOpen(s, access)
			retry := in
			out, err := s.Open(test.setup(s, p, &in), "recovery-refused", in)
			if out != nil || !connectorStoreUnavailable(err) || hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
				t.Fatal("recovery refusal changed class", out, err)
			}
			if log := p.take(); !slices.Equal(log, test.log) {
				t.Fatalf("effects %v, want %v", log, test.log)
			}
			// The origin answers stopped health only while it is neither
			// consumed nor retired; the session test
			// TestOpenRecoveryRefusalsConsumeExactly pins each of the two
			// and the attempt window apart.
			answered, _ := healthCall(t, s, context.Background(), stopped, "")
			if access.publications != 1 || connectorRecoveryReserved(s) || (answered != nil && answered.Status == "ok") == (test.consumed || test.retired) ||
				(operationClaimed(s.root, "recovery-refused")) != test.claimed {
				t.Fatal("recovery refusal consumed, claimed or published the wrong things", access.publications, answered)
			}
			// The raced edit ends as known, so that the ledger blocks nothing.
			heldLedger(s.mutations(), func(held repoport.LedgerHeld[*commandcap.Attempt]) {
				held.Finish(repoport.LedgerFinishParams{
					ID:      "raced-pending",
					Outcome: settled,
				})
			})
			out, err = s.Open(context.Background(), "recovery-retry", retry)
			if test.consumed != (err != nil) || access.publications != map[bool]int{
				false: 2,
				true:  1,
			}[test.consumed] {
				t.Fatal("the origin's one recovery attempt was not kept exactly", out, err)
			}
		})
	}
}

// A manual Open retires the closed origin only after every check before its
// slot is installed, and before its first possible publication: a manual Open
// refused earlier, even after its claim, keeps the origin, so the recovery
// Open after it is admitted. That a manual Open that reaches its publication
// has forgotten the origin by then is pinned by the session test
// TestOpenManualForgetsTheClosedOriginBeforePublication.
func TestConnectorRecoveryManualOpenForgetsTheOriginBeforePublication(t *testing.T) {
	s, access, _, _, in := connectorMutationFixture(t)
	in, _ = closeRecoveryFixture(t, s, in)
	manual := in
	manual.RecoveryFrom = nil
	zero := manual
	zero.ConnectorGeneration = "0"
	if out, err := s.Open(context.Background(), "manual-zero", zero); out != nil || err == nil {
		t.Fatal("a manual Open at generation zero opened", err)
	}
	now := access.clock.now
	access.clock.now = access.approval.ExpiresAt.Add(time.Second)
	if out, err := s.Open(context.Background(), "manual-expired", manual); out != nil || err == nil {
		t.Fatal("a manual Open past its approval opened", err)
	}
	access.clock.now = now
	if out := connectorOpen(t, s, "recovery", in); out.Endpoint.Binding.RuntimeId != in.RuntimeId || access.publications != 2 {
		t.Fatal("a refused manual Open forgot the origin", out)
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
	stopped := healthStoppedQuery(t, s)
	reason := "owner_stop"
	in, _ = closeRecoveryFixtureFor(t, s, in, &reason)
	invalid := in
	invalid.LaunchDigest = "not a digest"
	if envelope.ValidateValue("ComputerConnectorOpen", invalid) == nil {
		t.Fatal("the fixture request is wire-valid")
	}
	body, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	// The origin still answers stopped health, so it is neither consumed nor
	// retired, and the recovery Open at the end is admitted. The attempt
	// window is not observable here; the refusal comes before the admission
	// (TestOpenRefusalsBeforeTheClaimConsumeNothing pins the window).
	unchanged := func(operation string) {
		t.Helper()
		if got := healthRead(t, s, stopped); got.State != "stopped" || operationClaimed(s.root, operation) ||
			access.publications != 1 || connectorRecoveryReserved(s) {
			t.Fatal("an invalid Open changed connector state", operation, got, access.publications)
		}
	}
	out, err := connectorOpening(s).Handle(context.Background(), envelope.Request{
		RequestID:   "request",
		OperationID: "invalid-open",
		Body:        body,
	})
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
			strings.Contains(g, "/publication.(*Capability).refreshOnce(") && strings.Contains(g, "(*SettingsMutationIngress).edit(") {
			return true
		}
	}
	return false
}

type settingsEditOutcome struct {
	out *mutation.Outcome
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
		out, err := s.mutations().edit(ctx, operation, in)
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

// reserveRecovery takes the ledger's recovery reservation as a recovery Open
// does once its consent is current.
func reserveRecovery(s *computerConnector) bool {
	reserved, err := s.mutations().ReserveRecovery(context.Background(), identity.ChatGPT)
	return reserved && err == nil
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
	claims := operationClaims(s.root)
	done := pauseSettingsEditInRefresh(t, s, context.Background(), "paused-edit", recoverySettingsEdit(in))
	reserved := reserveRecovery(s)
	s.root.effects.Unlock()
	edit := <-done
	if !reserved {
		t.Fatal("recovery could not reserve a settled ledger")
	}
	if edit.out != nil || edit.err == nil || edit.err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("edit crossed a recovery reservation taken after its early check", edit.out, edit.err)
	}
	if ledgerSize(s.mutations()) != 0 || operationClaimed(s.root, "paused-edit") || operationClaims(s.root) != claims ||
		journal.admits != 0 || native.calls != 0 || !ledgerRecoveryReserved(s.mutations()) {
		t.Fatal("refused edit recorded, claimed, reached an effect or released the reservation")
	}
	if disposition, err := s.mutations().RecoveryDisposition(context.Background(), repoport.RecoveryDispositionParams{
		Client:   identity.ChatGPT,
		Reserved: true,
	}); err != nil || disposition != ledger.SettledLedger {
		t.Fatal("refused edit unsettled the reserved ledger", disposition, err)
	}
	s.mutations().ReleaseRecovery(identity.ChatGPT)
	if out, err := s.mutations().edit(context.Background(), "after-release", recoverySettingsEdit(in)); err != nil || out == nil || out.Phase != "completed" {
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
	entered, release := make(chan struct{}), make(chan struct{})
	journal.beforeAdmit = func() {
		journal.beforeAdmit = nil
		close(entered)
		<-release
	}
	done := make(chan settingsEditOutcome, 1)
	go func() {
		out, err := s.mutations().edit(context.Background(), "pending-edit", recoverySettingsEdit(in))
		done <- settingsEditOutcome{out, err}
	}()
	<-entered
	record, ok := ledgerRecord(s.mutations(), "pending-edit")
	took := reserveRecovery(s)
	reserved := ledgerRecoveryReserved(s.mutations())
	close(release)
	edit := <-done
	if !ok || !record.Pending || !operationClaimed(s.root, "pending-edit") {
		t.Fatal("edit was not admitted and claimed before its effect")
	}
	if took || reserved {
		t.Fatal("recovery reserved a ledger with a pending edit")
	}
	if edit.err != nil || edit.out == nil || edit.out.Phase != "completed" || journal.admits != 1 || native.calls != 1 {
		t.Fatal("refused recovery disturbed the admitted edit", edit.out, edit.err)
	}
	if record, ok = ledgerRecord(s.mutations(), "pending-edit"); !ok || record.Pending || !record.Settled {
		t.Fatal("completed edit did not settle its record")
	}
	if !reserveRecovery(s) {
		t.Fatal("settled ledger refused recovery")
	}
	if out, err := s.mutations().edit(context.Background(), "reserved-edit", recoverySettingsEdit(in)); out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed" {
		t.Fatal("edit crossed the later reservation", out, err)
	}
	s.mutations().ReleaseRecovery(identity.ChatGPT)
}

// R11, cancellation. Every terminal path of a cancelled edit leaves the ledger
// without a pending record: cancelled before admission it leaves nothing and
// consumes nothing; cancelled after its claim it leaves a terminal, unsettled
// record that refuses recovery and the ID for good. A cancelled recovery Open
// releases its reservation.
func TestConnectorRecoverySettingsCancellationLeavesNoPendingRecord(t *testing.T) {
	type expect struct {
		recorded bool
		settled  bool
		effect   bool
		reserve  bool // recovery can reserve the ledger afterwards
	}
	for _, test := range []struct {
		name string
		want expect
	}{
		{"before admission", expect{reserve: true}},
		{"after claim", expect{
			recorded: true,
			settled:  false,
			reserve:  false,
		}},
		{"during effect", expect{
			recorded: true,
			settled:  false,
			effect:   true,
			reserve:  false,
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, journal, native, in := connectorMutationFixture(t)
			in, disposition := closeRecoveryFixture(t, s, in)
			if disposition != "settled" {
				t.Fatal(disposition)
			}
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
				edit.out, edit.err = s.mutations().edit(ctx, "cancelled-edit", recoverySettingsEdit(in))
			case "during effect":
				native.after = func() { native.after = nil; cancel() }
				edit.out, edit.err = s.mutations().edit(ctx, "cancelled-edit", recoverySettingsEdit(in))
			}
			if edit.err == nil || edit.out != nil {
				t.Fatal("cancelled edit disclosed a result", edit.out, edit.err)
			}
			record, recorded := ledgerRecord(s.mutations(), "cancelled-edit")
			if recorded != test.want.recorded || recorded && (record.Pending || record.Settled != test.want.settled) {
				t.Fatalf("cancelled edit left the wrong record: recorded=%v %#v", recorded, record)
			}
			if (native.calls == 1) != test.want.effect || native.calls > 1 {
				t.Fatal("cancelled edit claimed or reached an effect", native.calls)
			}
			if reserveRecovery(s) != test.want.reserve {
				t.Fatal("recovery reservation after cancellation")
			}
			if test.want.reserve {
				s.mutations().ReleaseRecovery(identity.ChatGPT)
			}
			// Refused before admission, the ID was never consumed; once
			// admitted, it never regains an attempt.
			out, err := s.mutations().edit(context.Background(), "cancelled-edit", recoverySettingsEdit(in))
			if test.want.recorded && (out != nil || err == nil || err.Error() != "settings_mutation_attempt_consumed") ||
				!test.want.recorded && (err != nil || out == nil || out.Phase != "completed" || native.calls != 1) {
				t.Fatal("repeat after cancellation", out, err)
			}
			// An unrecorded ID was unclaimed, as its completed repeat shows; a
			// recorded one is claimed.
			if test.want.recorded && !operationClaimed(s.root, "cancelled-edit") {
				t.Fatal("admitted edit left its ID unclaimed")
			}
			if native.calls > 1 || ledgerRecoveryReserved(s.mutations()) {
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
		start := s.Dial
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		entered := make(chan bool, 1)
		s.Dial = func(startCtx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
			entered <- ledgerRecoveryReserved(s.mutations())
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
		if ledgerRecoveryReserved(s.mutations()) || ledgerSize(s.mutations()) != 0 {
			t.Fatal("cancelled recovery Open kept its reservation or changed the ledger")
		}
		if out, err := s.mutations().edit(context.Background(), "after-cancelled-recovery", recoverySettingsEdit(in)); err != nil || out == nil || out.Phase != "completed" || journal.admits != 1 || native.calls != 1 {
			t.Fatal("released reservation still refused a fresh edit", out, err)
		}
	})
}

// recoveryWaitsForLedger reports whether the named recovery step has reached
// the ledger's own mutex, rather than an earlier authority mutex.
func recoveryWaitsForLedger(step string) bool {
	buffer := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buffer, true)
		if n < len(buffer) {
			return recoveryStackWaitsForLedger(string(buffer[:n]), step)
		}
		buffer = make([]byte, 2*len(buffer))
	}
}

// recoveryStep names, for each step of a recovery, the session's method and the
// ledger's beneath it.
var recoveryStep = map[string]struct {
	session string
	written string
}{
	"ReserveRecovery":  {"reserveRecovery", "reserveRecovery"},
	"CheckRecovery":    {"recheckRecovery", "recoveryDisposition"},
	"CloseDisposition": {"Close", "recoveryDisposition"},
}

func recoveryStackWaitsForLedger(stack, step string) bool {
	method, known := recoveryStep[step]
	if !known {
		return false
	}
	for _, g := range strings.Split(stack, "\n\n") {
		header, _, _ := strings.Cut(g, "\n")
		if !strings.Contains(header, "[sync.Mutex.Lock") && !strings.Contains(header, "[semacquire") {
			continue
		}
		session, written := false, false
		for _, line := range strings.Split(g, "\n") {
			session = session || strings.Contains(line, "/app/capabilities/session.(*Capability[") && strings.Contains(line, "])."+method.session+"(")
			written = written || strings.Contains(line, "/app/capabilities/ledger.(*book[") && strings.Contains(line, "])."+method.written+"(")
		}
		if session && written {
			return true
		}
	}
	return false
}

func TestRecoveryWaitsForLedger(t *testing.T) {
	for _, tc := range []struct {
		step    string
		session string
		written string
	}{
		{"ReserveRecovery", "reserveRecovery", "reserveRecovery"},
		{"CheckRecovery", "recheckRecovery", "recoveryDisposition"},
		{"CloseDisposition", "Close", "recoveryDisposition"},
	} {
		t.Run(tc.step, func(t *testing.T) {
			blocked := "goroutine 42 [sync.Mutex.Lock]:\n"
			session := "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session.(*Capability[...])." + tc.session + "(\n"
			written := "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger.(*book[...])." + tc.written + "(\n"
			wrong := "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger.(*book[...]).releaseRecovery(\n"
			for _, test := range []struct {
				name  string
				stack string
				want  bool
			}{
				{"earlier mutex", blocked + session, false},
				{"wrong ledger method", blocked + wrong + session, false},
				{"separate goroutines", blocked + session + "\n" + blocked + written, false},
				{"ledger mutex", blocked + written + session, true},
			} {
				t.Run(test.name, func(t *testing.T) {
					if got := recoveryStackWaitsForLedger(test.stack, tc.step); got != test.want {
						t.Fatalf("ledger wait = %v, want %v", got, test.want)
					}
				})
			}
		})
	}
}

// Lock order: recovery reads consent under the approval projection, the Store,
// the root fence and the root state, releases all of them and only then takes
// the operation ledger. While a ledger holder blocks the reservation or the
// recheck of a recovery Open, or the classification a Close answers, none of
// the authority gates of consent is held. An Open holds the root publication IO
// lock around its reservation and recheck; a Close does not hold it.
func TestConnectorRecoveryReleasesAuthorityHoldsBeforeTheLedger(t *testing.T) {
	for _, name := range []string{"ReserveRecovery", "CheckRecovery", "CloseDisposition"} {
		t.Run(name, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			var run func() error
			// holdLedger takes the ledger gate on a goroutine of its own, inside
			// an operation of the ledger, until release is called.
			written, release := s.mutations(), func() {}
			locked := false
			holdLedger := func() {
				entered, proceed, left := make(chan struct{}), make(chan struct{}), make(chan struct{})
				go func() {
					defer close(left)
					heldLedger(written, func(repoport.LedgerHeld[*commandcap.Attempt]) { close(entered); <-proceed })
				}()
				<-entered
				release = sync.OnceFunc(func() { close(proceed); <-left })
				t.Cleanup(release)
				locked = true
			}
			if name == "CloseDisposition" {
				run = func() error {
					_, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: connectorEndpointOf(t, s).current(t).Endpoint.Binding})
					return err
				}
			} else {
				in, disposition := closeRecoveryFixture(t, s, in)
				if disposition != "settled" {
					t.Fatal(disposition)
				}
				run = func() error {
					_, err := s.Open(context.Background(), "recovery", in)
					return err
				}
			}
			if name == "CheckRecovery" {
				// The fourth consent read of a recovery Open is its first recheck.
				reads := 0
				access.after = func() {
					if reads++; reads == 3 {
						access.after = func() { access.after = nil; holdLedger() }
					}
				}
			} else {
				holdLedger()
			}
			done := make(chan error, 1)
			go func() { done <- run() }()
			heldEventually(t, "the ledger wait", func() bool { return recoveryWaitsForLedger(name) })
			held := []bool{!s.root.approvalProjection.TryLock(), mutexHeld(&s.root.guard.mu), mutexHeld(&s.root.mu), mutexHeld(&s.root.effects)}
			if !held[0] {
				s.root.approvalProjection.Unlock()
			}
			if !locked {
				t.Fatal("the ledger was never held")
			}
			release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(held, []bool{false, false, false, name != "CloseDisposition"}) {
				t.Fatal("projection, fence or state held across the ledger wait, or effects held otherwise than by an Open", held)
			}
			if ledgerRecoveryReserved(s.mutations()) {
				t.Fatal("the reservation outlived its Open")
			}
		})
	}
}

// Consent is current only strictly before its expiry, for the reservation and
// for the recheck of a recovery Open.
func TestConnectorRecoveryRefusesExpiredConsent(t *testing.T) {
	for _, expired := range []string{"reservation", "recheck"} {
		t.Run(expired, func(t *testing.T) {
			s, access, _, _, in := connectorMutationFixture(t)
			in, disposition := closeRecoveryFixture(t, s, in)
			if disposition != "settled" {
				t.Fatal(disposition)
			}
			// The consent reads of a recovery Open are its refresh, its current
			// approval, its reservation and its first recheck. The clock moves
			// after one read and so judges the next.
			reads, reserved := 0, false
			access.after = func() {
				switch reads++; {
				case reads == 2 && expired == "reservation":
					access.clock.now = access.approval.ExpiresAt
				case reads == 2:
					access.clock.now = access.approval.ExpiresAt.Add(-time.Millisecond)
				case reads == 3 && expired == "recheck":
					access.clock.now = access.approval.ExpiresAt
				case reads == 4:
					reserved = ledgerRecoveryReserved(s.mutations())
				}
			}
			out, err := s.Open(context.Background(), "recovery", in)
			if out != nil || !connectorStoreUnavailable(err) || ledgerRecoveryReserved(s.mutations()) {
				t.Fatal("expired consent passed", out, err)
			}
			if expired == "reservation" && reads != 3 {
				t.Fatal("expired consent reserved the ledger", reads)
			}
			if expired == "recheck" && (reads != 4 || !reserved) {
				t.Fatal("current consent refused, or expired consent passed the recheck", reads, reserved)
			}
		})
	}
}

// The ledger the Close named stays the owner of the reservation: when
// composition replaces it during the recovery Open, the recheck refuses, the
// original reservation is released and the replacement is never reserved.
func TestConnectorRecoveryReleasesTheOriginalLedger(t *testing.T) {
	s, _, _, _, in := connectorMutationFixture(t)
	in, disposition := closeRecoveryFixture(t, s, in)
	if disposition != "settled" {
		t.Fatal(disposition)
	}
	original := s.mutations()
	deps, _, _ := chatMutationDependencies()
	replacement, err := settingsMutations(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	start := s.Dial
	reserved := false
	s.Dial = func(ctx context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		reserved = ledgerState(original).Reserved == identity.ChatGPT
		if taken, err := replacement.ReserveRecovery(ctx, identity.ChatGPT); err != nil || !taken {
			t.Fatal("replacement reservation", taken, err)
		}
		s.root.mutations = replacement
		return start(ctx, binding, methods)
	}
	out, err := s.Open(context.Background(), "recovery-swapped", in)
	if out != nil || !hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("a replaced ledger passed the recheck", out, err)
	}
	if !reserved || ledgerRecoveryReserved(original) || ledgerState(replacement).Reserved != identity.ChatGPT {
		t.Fatal("the original reservation was not released exactly", reserved, ledgerRecoveryReserved(original), ledgerRecoveryReserved(replacement))
	}
}
