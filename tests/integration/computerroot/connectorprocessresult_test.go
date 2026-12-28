package computerroot_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
)

// Actual root/connector/execution/application policy with controlled journal,
// physical roots and child values. Separate fixture roots represent known owner
// lifetimes; no real process, disk, clean boot or public endpoint is qualified.
type storedProcessDouble struct {
	*connectorProcessJournalDouble
	s     *computerConnector
	value *processsvc.TerminalResult
	loads int
	after func()
	err   error
}

func (r *storedProcessDouble) LoadProcessTerminal(_ context.Context, id domain.Identity) (*processsvc.TerminalResult, error) {
	if !r.s.mutations().fixture().TryLock() {
		return nil, errors.New("load under ledger gate")
	}
	r.s.mutations().fixture().Gate().Unlock()
	if connectorKeptGuard(r.s) == nil || !connectorGuardFree(r.s) {
		return nil, errors.New("load under current owner gate")
	}
	r.loads++
	if id != (domain.Identity{Scope: domain.ScopeConnector, OperationID: "process-operation", OwnerID: r.s.root.ownerID,
		ProfileID: r.s.root.peer.ProfileId, ComputerID: r.s.root.computerID}) {
		return nil, errors.New("wrong root-selected identity")
	}
	if r.after != nil {
		r.after()
	}
	if r.value == nil {
		return nil, r.err
	}
	copy := r.value.Clone()
	return &copy, r.err
}

func storedProcessFixture(t *testing.T) (*computerConnector, *storedProcessDouble, *connectorProcessNativeDouble, *connectorProcessObservation, processct.ReadRequest) {
	t.Helper()
	original, _, _, child, _ := connectorProcessFixture(t)
	start := startConnectorProcessFixture(t, original, child)
	child.terminal = true
	current, err := original.processObservation(context.Background(), connectorSlotHandle(t, original))
	if err != nil {
		t.Fatal(err)
	}
	_, snapshot := processSnapshot(original, start.OperationID)
	captured, err := snapshot.Service.CaptureTerminal(context.Background(), processsvc.CaptureTerminalCommand{Current: current, Workspace: child})
	if err != nil {
		t.Fatal(err)
	}
	value := &captured.Terminal
	s, access, journal, physical, input := connectorProcessFixture(t)
	access.clock.now = access.clock.now.Add(16 * time.Second)
	input.RuntimeId, input.ConnectorGeneration = "successor-runtime", "9007199254740994"
	selectConnectorProcessSlot(t, s, access, input, "successor")
	reader := &storedProcessDouble{connectorProcessJournalDouble: journal, s: s, value: value}
	s.mutations().dependencies.Repository = reader
	selected, err := s.processObservation(context.Background(), connectorSlotHandle(t, s))
	if err != nil {
		t.Fatal(err)
	}
	return s, reader, physical, selected, processct.ReadRequest{Handle: start.Handle}
}

func readStoredFixture(s *computerConnector, current *connectorProcessObservation, physical *connectorProcessNativeDouble, request processct.ReadRequest) (*processct.ReadResponse, error) {
	return s.observeStoredProcess(context.Background(), current, "process-operation", request, func(seal processsvc.Seal) (processsvc.ObservationWorkspace, error) {
		if seal.WorkspaceID != physical.seal.WorkspaceID || seal.Root != physical.seal.Root || seal.Cwd != physical.seal.Cwd {
			return nil, errors.New("selected a replacement workspace")
		}
		return physical, nil
	})
}

func TestConnectorStoredProcessReadsOriginalWithoutChildOrSettlement(t *testing.T) {
	s, store, physical, current, request := storedProcessFixture(t)
	original := store.value.Clone()
	out, err := readStoredFixture(s, current, physical, request)
	if err != nil || out == nil || out.State != processct.Terminal || out.StdoutBase64 != "c2F2ZWQ=" || out.StderrBase64 != "ZXJy" || out.ExitCode == nil || *out.ExitCode != 7 {
		t.Fatal("retained value not disclosed", err)
	}
	if store.loads != 1 || physical.reads != 0 || physical.spawns != 0 || store.reserves != 0 || len(s.mutations().fixture().Records()) != 0 || store.value.Scope != original.Scope || store.value.Intent != original.Intent {
		t.Fatal("cold read reconstructed, renewed or settled work")
	}
	*out.ExitCode = 99
	request.StdoutOffset, request.StderrOffset = out.StdoutNext, out.StderrNext
	out, err = readStoredFixture(s, current, physical, request)
	if err != nil || out == nil || out.StdoutBase64 != "" || out.StderrBase64 != "" || *out.ExitCode != 7 || store.loads != 2 {
		t.Fatal("bounded EOF observation changed retained value", err)
	}
}

func TestConnectorStoredProcessCurrentAndOriginalFencesWin(t *testing.T) {
	for _, fault := range []string{"unknown-before", "withdraw-before", "withdraw-load", "unknown-load", "original-before", "original-load", "original-physical", "wrong-operation", "wrong-profile", "changed-root", "wrong-handle", "missing", "load-error"} {
		t.Run(fault, func(t *testing.T) {
			s, store, physical, current, request := storedProcessFixture(t)
			retainUnknown := func() {
				s.mutations().fixture().Gate().Lock()
				s.mutations().fixture().Put("process-operation", &settingsMutationOperation{ConnectorScope: true, Process: processsvc.Fixture{PublishAttempted: true}.Attempt(), Failure: connectorProcessUnknown()})
				s.mutations().fixture().Gate().Unlock()
			}
			switch fault {
			case "unknown-before":
				s.root.rootState().SetUnknown(true)
			case "withdraw-before":
				connectorSlotHandle(t, s).Attachment().Guard.Close()
			case "withdraw-load":
				store.after = connectorSlotHandle(t, s).Attachment().Guard.Close
			case "unknown-load":
				store.after = func() { s.root.rootState().SetUnknown(true) }
			case "original-before":
				retainUnknown()
			case "original-load":
				store.after = retainUnknown
			case "original-physical":
				physical.afterProbe = retainUnknown
			case "wrong-operation":
				store.value.Intent.OperationID = "other"
			case "wrong-profile":
				store.value.Scope.Host.ProfileID = "other"
			case "changed-root":
				physical.seal.RootIdentity.Inode = "changed"
			case "wrong-handle":
				request.Handle = "different"
			case "missing":
				store.value = nil
			case "load-error":
				store.err = errors.New("controlled unreadable result")
			}
			out, err := readStoredFixture(s, current, physical, request)
			if out != nil || err == nil || store.loads > 1 || physical.reads != 0 || physical.spawns != 0 || store.reserves != 0 {
				t.Fatal("cold result crossed owner boundary", err)
			}
			if (fault == "unknown-before" || fault == "withdraw-before" || fault == "original-before") && store.loads != 0 {
				t.Fatal("preflight refusal entered repository")
			}
			if (fault == "original-before" || fault == "original-load" || fault == "original-physical") && s.mutations().fixture().Records()["process-operation"].Settled {
				t.Fatal("saved bytes settled retained UNKNOWN")
			}
		})
	}
}

func TestConnectorStoredProcessLostPublicationCannotFallBackToChild(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, err: errors.New("controlled lost publication ACK")}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	if _, err := s.retainProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID); err == nil {
		t.Fatal("lost publication accepted")
	}
	reads := child.reads
	if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processct.ReadRequest{Handle: start.Handle}); out != nil || err == nil || child.reads != reads || publisher.publishes != 1 {
		t.Fatal("live child cleared publication uncertainty")
	}
}

func TestConnectorProcessLatePublicationFenceWinsDuringObservation(t *testing.T) {
	for _, when := range []string{"child-io", "final-physical", "known-during-child"} {
		t.Run(when, func(t *testing.T) {
			s, _, journal, child, _ := connectorProcessFixture(t)
			publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s,
				digest: strings.Repeat("a", 64), err: errors.New("controlled late lost publication ACK")}
			if when == "known-during-child" {
				publisher.err = nil
			}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, child)
			child.terminal = true
			slot := connectorSlotHandle(t, s)
			publish := func() {
				child.afterRead, child.afterProbe = nil, nil
				_, err := s.retainProcess(context.Background(), slot, start.OperationID)
				if (when == "known-during-child") != (err == nil) {
					t.Fatal("publication fixture did not reach intended outcome", err)
				}
			}
			if when == "final-physical" {
				child.afterProbe = func() {
					if child.probes == 2 {
						publish()
					}
				}
			} else {
				child.afterRead = publish
			}
			out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processct.ReadRequest{Handle: start.Handle})
			if when == "known-during-child" {
				if err != nil || out == nil || out.State != processct.Terminal {
					t.Fatal("known publication prevented current read", err)
				}
			} else {
				var failure *processct.Failure
				if out != nil || !errors.As(err, &failure) || failure.Outcome != "outcome_unknown" || s.mutations().fixture().Records()[start.OperationID].Settled {
					t.Fatal("late unknown publication disclosed a live terminal result or lost its classification", err)
				}
			}
			if publisher.publishes != 1 || child.spawns != 1 || journal.reserves != 1 {
				t.Fatal("publication interleaving repeated execution")
			}
		})
	}
}

func TestConnectorProcessReadWaitsForOriginalPublication(t *testing.T) {
	for _, fault := range []string{"known", "lost-ack", "withdrawn", "cancelled-read", "lease-deadline"} {
		t.Run(fault, func(t *testing.T) {
			s, access, journal, child, _ := connectorProcessFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			var releaseOnce sync.Once
			defer releaseOnce.Do(func() { close(release) })
			publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64), after: func() { close(entered); <-release }}
			if fault == "lost-ack" {
				publisher.err = errors.New("controlled original publication ACK loss")
			}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, child)
			child.terminal = true
			close(child.completed)
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("original publication did not start")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			waiting := &processDrainContext{Context: ctx, entered: make(chan struct{})}
			// Admit once, then approach that exact lease's expiry. The publisher
			// is blocked above and does not use this controlled fixture clock.
			selected, err := s.processObservation(waiting, connectorSlotHandle(t, s))
			if err != nil {
				t.Fatal(err)
			}
			if fault == "lease-deadline" {
				access.clock.now = selected.Deadline().Add(-20 * time.Millisecond)
			}
			record, snapshot := processSnapshot(s, start.OperationID)
			guard := processsvc.Guard(s.Commands().Connector(), selected, start.OperationID, record.Process)
			contract, _ := processct.New(snapshot.Service)
			observer, err := contract.ConnectorObserver(guard, child)
			if err != nil {
				t.Fatal(err)
			}
			type result struct {
				out *processct.ReadResponse
				err error
			}
			read := make(chan result, 1)
			go func() {
				out, err := observer.Read(waiting, processct.ReadRequest{Handle: start.Handle})
				read <- result{out, err}
			}()
			select {
			case got := <-read:
				t.Fatalf("in-flight original publication became an immediate result: %+v %v", got.out, got.err)
			case <-waiting.entered:
			case <-time.After(2 * time.Second):
				t.Fatal("read neither awaited original publication nor completed")
			}
			if !s.mutations().fixture().TryLock() {
				t.Fatal("wait holds ledger gate")
			}
			s.mutations().fixture().Gate().Unlock()
			gate := connectorGuardGate(s, connectorSlotHandle(t, s).Attachment().Guard)
			if !gate.TryLock() {
				t.Fatal("wait holds connector gate")
			}
			gate.Unlock()
			if fault == "withdrawn" {
				connectorSlotHandle(t, s).Attachment().Guard.Close()
			}
			if fault == "cancelled-read" {
				cancel()
			}
			// Cancellation and expiry must finish while publication is STILL
			// blocked, without cancelling or tainting that original attempt.
			if fault != "cancelled-read" && fault != "lease-deadline" {
				releaseOnce.Do(func() { close(release) })
			}
			var got result
			select {
			case got = <-read:
			case <-time.After(2 * time.Second):
				t.Fatal("read failed to join original result")
			}
			releaseOnce.Do(func() { close(release) })
			awaitProcessCollection(t, s, start.OperationID)
			if fault == "known" {
				if got.err != nil || got.out == nil || got.out.State != processct.Terminal {
					t.Fatal("known publication prevented read", got.err)
				}
			} else if got.err == nil || got.out != nil {
				t.Fatal("lost ACK, withdrawal or cancellation disclosed output", fault)
			}
			if fault == "lost-ack" {
				var failed *processct.Failure
				if !errors.As(got.err, &failed) || failed.Outcome != "outcome_unknown" {
					t.Fatal("lost ACK classification changed", got.err)
				}
			}
			if (fault == "cancelled-read" || fault == "lease-deadline") && !s.mutations().fixture().Records()[start.OperationID].Settled {
				t.Fatal("cancelled read tainted original publication")
			}
			if publisher.publishes != 1 || child.spawns != 1 || journal.reserves != 1 {
				t.Fatal("wait repeated publication or execution")
			}
		})
	}
}
