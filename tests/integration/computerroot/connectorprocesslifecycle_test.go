package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// These are actual root/service/connector owners with a controlled child and
// repository. Completion notifications and terminal facts are explicit fixtures;
// no process, native storage, application launch or external caller is exercised.
func awaitProcessCollection(t *testing.T, s *computerConnector, operation string) {
	t.Helper()
	awaitProcessCollectionDone(t, processCollectionDone(s, operation))
}

// ownerBound is how long a test waits for a held owner: to reach its hold and,
// once released, to end.
const ownerBound = 30 * time.Second

// beside runs the original owner of an attempt beside the test. The channel
// holds its outcome and is closed behind it, so a second wait ends at once.
func beside(owner func() error) <-chan error {
	ended := make(chan error, 1)
	go func() {
		ended <- owner()
		close(ended)
	}()
	return ended
}

// awaitHeld waits until the owner entered its hold, and fails where it ended
// before that or did neither in time.
func awaitHeld(t *testing.T, entered <-chan struct{}, ended <-chan error) {
	t.Helper()
	select {
	case <-entered:
	case err := <-ended:
		t.Fatal("the owner ended before it was held", err)
	case <-time.After(ownerBound):
		t.Fatal("the owner did not reach its hold")
	}
}

// awaitEnded is the outcome of a released owner.
func awaitEnded(t *testing.T, ended <-chan error) (err error) {
	t.Helper()
	select {
	case err = <-ended:
	case <-time.After(ownerBound):
		t.Error("the released owner did not end")
	}
	return err
}

// Snapshot before releasing a controlled child so the wait cannot contend with
// the publisher's out-of-gate checks after completion or an original cancel ACK.
func processCollectionDone(s *computerConnector, operation string) <-chan struct{} {
	var done <-chan struct{}
	heldLedger(s.mutations(), func(held repoport.LedgerHeld[*commandcap.Attempt]) {
		record, _ := readOperation(held, operation)
		done = record.Process.CollectionDone()
	})
	return done
}

func awaitProcessCollectionDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("original process collection did not complete")
	}
}

func TestConnectorProcessLifecycleRetainsAfterOriginalConnectorClosed(t *testing.T) {
	s, access, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	ctx, cancel := context.WithCancel(context.Background())
	start, err := s.startProcess(ctx, connectorSlotHandle(t, s), "process-operation", "process-call", child.selectLaunch)
	if err != nil {
		t.Fatal(err)
	}
	originalSlot := connectorSlotHandle(t, s)
	cancel() // The original MCP request is finished, not the owning backend.
	access.clock.now = access.clock.now.Add(time.Minute)
	connectorClose(t, s)
	child.terminal = true
	collectionDone := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 1 || publisher.result == nil || child.reads != 1 || child.probes != 0 || child.spawns != 1 || journal.reserves != 1 {
		t.Fatal("lifecycle did not retain exact original output without new effects or READ authority")
	}
	if publisher.result.Scope != journal.scope || publisher.result.Intent != journal.intent || string(publisher.result.Observation.Stdout) != "saved" {
		t.Fatal("original result changed")
	}
	if out, err := s.observeProcess(context.Background(), originalSlot, start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil {
		t.Fatal("private retention restored old disclosure authority")
	}
	if s.Commands().DrainProcesses(context.Background()) != nil || s.mutations().freezeForRetirement() != nil {
		t.Fatal("known result cannot retire")
	}
}

func TestConnectorProcessLifecycleReadDoesNotTriggerPublication(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle}); err != nil || out.State != process.Terminal {
		t.Fatal("controlled terminal read failed", err)
	}
	if publisher.publishes != 0 || ledgerSettled(s.mutations(), start.OperationID) {
		t.Fatal("READ published or settled original process")
	}
	collectionDone := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 1 || !ledgerSettled(s.mutations(), start.OperationID) {
		t.Fatal("completion did not publish independently")
	}
}

func TestConnectorProcessLifecycleLostStartDisclosureRetainsOriginal(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	child.afterSpawn = connectorSlotHandle(t, s).Attachment().Guard.Close
	start, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "process-call", child.selectLaunch)
	if start != nil || err == nil || child.spawns != 1 {
		t.Fatal("fixture did not lose original disclosure")
	}
	var failure *domain.ProcessFailure
	if !errors.As(err, &failure) || failure.Code != "PROCESS_OUTCOME_UNKNOWN" || !failure.Unknown {
		t.Fatal("dispatched process was classified as refused", err)
	}
	outcome := processrpc.ProcessOutcome(err)
	if outcome.Status != "unknown" || outcome.Code != "PROCESS_OUTCOME_UNKNOWN" {
		t.Fatal("wire lost the original execution uncertainty", outcome)
	}
	child.terminal = true
	collectionDone := processCollectionDone(s, "process-operation")
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 1 || publisher.result == nil || !ledgerSettled(s.mutations(), "process-operation") || child.spawns != 1 || journal.reserves != 1 {
		t.Fatal("lost disclosure forgot child or repeated execution")
	}
}

func TestConnectorProcessLifecycleUnknownNeverRetiresOrReplays(t *testing.T) {
	for _, fault := range []string{"completion", "read", "lost-ack", "late-lifetime", "bad-digest"} {
		t.Run(fault, func(t *testing.T) {
			s, _, journal, child, _ := connectorProcessFixture(t)
			publisher := &connectorProcessPublisherDouble{
				connectorProcessJournalDouble: journal,
				s:                             s,
				digest:                        strings.Repeat("a", 64),
			}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, child)
			child.terminal = true
			switch fault {
			case "completion":
				child.completionErr = errors.New("unknown completion")
			case "read":
				child.readErr = errors.New("unknown original output")
			case "lost-ack":
				publisher.err = errors.New("saved bytes with lost ACK")
			case "late-lifetime":
				publisher.after = s.endBackend
			case "bad-digest":
				publisher.digest = "invalid"
			}
			collectionDone := processCollectionDone(s, start.OperationID)
			close(child.completed)
			awaitProcessCollectionDone(t, collectionDone)
			if record, snapshot := processSnapshot(s, start.OperationID); record.Settled || snapshot.CollectionErr == nil {
				t.Fatal("unknown collection became settlement")
			}
			published := publisher.publishes
			child.completionErr, child.readErr, publisher.err, publisher.after = nil, nil, nil, nil
			publisher.digest = strings.Repeat("a", 64)
			if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil {
				t.Fatal("fresh live read erased collection uncertainty")
			}
			if s.Commands().DrainProcesses(context.Background()) == nil || s.mutations().freezeForRetirement() == nil || publisher.publishes != published || child.spawns != 1 || journal.reserves != 1 {
				t.Fatal("unknown retried, retired or repeated execution")
			}
		})
	}
}

type processDrainContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
}

func (c *processDrainContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestConnectorProcessLifecycleRetirementWaitsForKnownPublication(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
		after:                         func() { close(entered); <-release },
	}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	close(child.completed)
	<-entered
	ctx := &processDrainContext{
		Context: context.Background(),
		entered: make(chan struct{}),
	}
	drained := make(chan error, 1)
	go func() { drained <- s.Commands().DrainProcesses(ctx) }()
	<-ctx.entered
	if _, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "another-process", "another-call", child.selectLaunch); err == nil || child.spawns != 1 {
		t.Error("retirement allowed another process")
	}
	select {
	case <-drained:
		t.Error("retirement crossed publication without ACK")
	default:
	}
	close(release)
	if err := <-drained; err != nil {
		t.Fatal(err)
	}
	awaitProcessCollection(t, s, start.OperationID)
	if publisher.publishes != 1 || s.mutations().freezeForRetirement() != nil {
		t.Fatal("known final ACK failed retirement")
	}
}

func TestConnectorProcessLifecycleUncompletedQuitRemainsFenced(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if s.Commands().DrainProcesses(ctx) == nil || s.mutations().freezeForRetirement() == nil || child.spawns != 1 {
		t.Fatal("uncompleted child retired or was replayed")
	}
	child.terminal = true
	collectionDone := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 0 || s.Commands().DrainProcesses(context.Background()) == nil || s.mutations().freezeForRetirement() == nil {
		t.Fatal("late terminal facts erased original failed retirement")
	}
}

// Isolate the test waiter's notification selection and gate behavior over one
// original command of a controlled child.
func TestConnectorProcessLifecycleCollectionWaitUsesOriginalNotification(t *testing.T) {
	s, _, _, child, _ := connectorProcessFixture(t)
	start := startConnectorProcessFixture(t, s, child)
	var originalDone <-chan struct{}
	heldLedger(s.mutations(), func(held repoport.LedgerHeld[*commandcap.Attempt]) {
		record := held.Attempt(start.OperationID)
		originalDone = record.Value.CollectionDone()
	})
	collectionDone := processCollectionDone(s, start.OperationID)
	if collectionDone != originalDone {
		t.Fatal("waiter did not select the original collection notification")
	}
	select {
	case <-collectionDone:
		t.Fatal("collection notification completed before selection")
	default:
	}
	// The collector closes the notification under the ledger gate, so the child
	// completes first. The gate is then held through the entire wait: a late
	// ledger acquisition by the waiter would prevent it from returning.
	child.terminal = true
	close(child.completed)
	select {
	case <-originalDone:
	case <-time.After(ownerBound):
		t.Fatal("original process collection did not complete")
	}
	heldLedger(s.mutations(), func(repoport.LedgerHeld[*commandcap.Attempt]) {
		waited := make(chan struct{})
		go func() {
			defer close(waited)
			awaitProcessCollectionDone(t, collectionDone)
		}()
		select {
		case <-waited:
		case <-time.After(2 * time.Second):
			t.Fatal("collection waiter acquired the ledger gate")
		}
	})
}

func TestConnectorProcessLifecycleWaitsForOriginalCancelACK(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "known",
			true:  "unknown",
		}[unknown], func(t *testing.T) {
			s, journal, child, _ := processWireFixture(t)
			publisher := &connectorProcessPublisherDouble{
				connectorProcessJournalDouble: journal,
				s:                             s,
				digest:                        strings.Repeat("a", 64),
			}
			s.mutations().dependencies.Repository = publisher
			start := processWireStarted(t, s)
			collectionDone := processCollectionDone(s, start.OperationId)
			entered, release := make(chan struct{}), make(chan struct{})
			child.cancelIO = func() { close(entered); <-release }
			if unknown {
				child.cancelErr = errors.New("lost original cancel ACK")
			}
			type cancelResult struct {
				out *processsvc.CancelProcessResult
				err error
			}
			cancelled := make(chan cancelResult, 1)
			slot := connectorSlotHandle(t, s)
			go func() {
				out, err := s.cancelProcess(context.Background(), slot, "cancel-lifecycle", start.OperationId, start.Handle)
				cancelled <- cancelResult{out, err}
			}()
			<-entered
			child.terminal = true
			close(child.completed)
			close(release)
			result := <-cancelled
			awaitProcessCollectionDone(t, collectionDone)
			if (result.err != nil) != unknown || child.cancels != 1 || child.spawns != 1 || journal.reserves != 1 {
				t.Fatal("original control outcome changed or repeated", result.err)
			}
			if unknown {
				if publisher.publishes != 0 || ledgerSettled(s.mutations(), start.OperationId) || s.Commands().DrainProcesses(context.Background()) == nil {
					t.Fatal("unknown cancel was upgraded by terminal output")
				}
			} else if publisher.publishes != 1 || result.out == nil || result.out.Status != process.CancelStatusRequested || s.Commands().DrainProcesses(context.Background()) != nil {
				t.Fatal("known original cancel failed terminal retention")
			}
		})
	}
}

// After a reopen the original collector still retains the terminal result
// on its one record, and only the current slot discloses it, under the
// current execution and call. The replaced slot's methods disclose nothing
// and control nothing; a cancel through the current slot is refused before
// it claims its operation ID.
func TestConnectorProcessWireReopenDeliversTerminalOnlyToCurrentSlot(t *testing.T) {
	s, journal, n, launch := processWireFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	processWireStarted(t, s)
	replaced := maps.Clone(connectorEndpointOf(t, s).methods)
	oldRead, oldCancel := processWireRead(t, s), processWireCancel(t, s)
	connectorClose(t, s)
	launch.RuntimeId = "next-runtime"
	connectorOpen(t, s, "next-open", launch)
	n.terminal = true
	done := processCollectionDone(s, "wire-process")
	close(n.completed)
	awaitProcessCollectionDone(t, done)
	kept := awaitProcessReleased(t, s, "wire-process")
	if record, _ := ledgerRecord(s.mutations(), "wire-process"); publisher.publishes != 1 || !record.Settled || kept.Publication == "" {
		t.Fatal("collector did not retain the original result after reopen")
	}
	current := connectorEndpointOf(t, s).current(t).Execution
	out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
	var result wire.ComputerConnectorProcessResult
	if out.Status != "ok" || json.Unmarshal(out.Data, &result) != nil || result.Execution != current || result.Execution == oldRead.Execution ||
		result.CallId != "read-call" || result.OperationId != "wire-process" || result.State != "terminal" || result.ExitCode == nil || *result.ExitCode != 7 || result.StdoutBase64 != "c2F2ZWQ=" {
		t.Fatal("current slot did not read the retained result", out.Status, out.Code, string(out.Data))
	}
	reads := n.reads
	for _, stale := range []struct {
		method    string
		operation string
		body      any
	}{{"computer.process.read", "", oldRead}, {"computer.process.cancel", "stale-cancel", oldCancel}} {
		raw, _ := json.Marshal(stale.body)
		got, err := replaced[stale.method].Handle(context.Background(), envelope.Request{
			OperationID: stale.operation,
			Body:        raw,
		})
		if err != nil {
			t.Fatal(err)
		}
		connectorExactOutcome(t, "replaced "+stale.method, got, envelope.Outcome{
			Status: "unknown",
			Code:   "PROCESS_OUTCOME_UNKNOWN",
		})
	}
	connectorExactOutcome(t, "current cancel", connectorMutationInvoke(t, s, "computer.process.cancel", "current-cancel", processWireCancel(t, s)),
		envelope.Outcome{
			Status: "refused",
			Code:   "PROCESS_CONTROL_LIFETIME_MISMATCH",
		})
	if n.reads != reads || n.cancels != 0 || operationClaimed(s.root, "stale-cancel") || operationClaimed(s.root, "current-cancel") || publisher.publishes != 1 || n.spawns != 1 {
		t.Fatal("replaced slot or refused control reached an effect or a claim")
	}
}

// Cancel against a published exit on the original slot is refused before it
// claims its operation ID or signals: already exited while the connector is
// current, unavailable once it is withdrawn.
func TestConnectorProcessWireCancelAfterPublicationClaimsNothing(t *testing.T) {
	for _, mode := range []string{"current", "withdrawn"} {
		t.Run(mode, func(t *testing.T) {
			s, journal, n, _ := processWireFixture(t)
			publisher := &connectorProcessPublisherDouble{
				connectorProcessJournalDouble: journal,
				s:                             s,
				digest:                        strings.Repeat("a", 64),
			}
			s.mutations().dependencies.Repository = publisher
			processWireStarted(t, s)
			n.terminal = true
			done := processCollectionDone(s, "wire-process")
			close(n.completed)
			awaitProcessCollectionDone(t, done)
			want := envelope.Outcome{
				Status: "refused",
				Code:   "PROCESS_ALREADY_EXITED",
			}
			if mode == "withdrawn" {
				connectorSlotHandle(t, s).Attachment().Guard.Close()
				want.Code = "PROCESS_UNAVAILABLE"
			}
			connectorExactOutcome(t, mode, connectorMutationInvoke(t, s, "computer.process.cancel", "late-cancel", processWireCancel(t, s)), want)
			record, _ := processSnapshot(s, "wire-process")
			if operationClaimed(s.root, "late-cancel") || n.cancels != 0 || record.Facts.Busy || record.Facts.Unknown || !record.Settled || publisher.publishes != 1 {
				t.Fatal("late cancel claimed, signalled or changed settlement")
			}
		})
	}
}
