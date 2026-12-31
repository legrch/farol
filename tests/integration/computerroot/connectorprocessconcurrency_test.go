package computerroot_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestConnectorProcessBusyCaptureRefusesCancelWithoutUnknownEffect(t *testing.T) {
	for _, busy := range []string{"capture", "cancel"} {
		t.Run(busy, func(t *testing.T) {
			s, journal, child, _ := processWireFixture(t)
			publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
			s.mutations().dependencies.Repository = publisher
			start := processWireStarted(t, s)
			p := s.mutations().fixture().Records()[start.OperationId].Process
			entered, proceed := make(chan struct{}), make(chan struct{})
			release := sync.OnceFunc(func() { close(proceed) })
			held := func() { close(entered); <-proceed }
			slot := connectorSlotHandle(t, s)
			// finished is the outcome of the original owner of the attempt.
			var finished <-chan error
			signals := 0
			if busy == "capture" {
				// The first terminal read is held before it returns, so no
				// publication has been attempted yet.
				child.afterRead = sync.OnceFunc(held)
				child.terminal = true
				done := processCollectionDone(s, start.OperationId)
				close(child.completed)
				finished = beside(func() error { <-done; return p.CollectionErr() })
			} else {
				child.cancelIO, signals = held, 1
				finished = beside(func() error {
					_, err := s.cancelProcess(context.Background(), slot, "cancel-held", start.OperationId, start.Handle)
					return err
				})
			}
			t.Cleanup(func() {
				release()
				awaitEnded(t, finished)
			})
			awaitHeld(t, entered, finished)
			out, err := s.cancelProcess(context.Background(), slot, "cancel-busy", start.OperationId, start.Handle)
			var failure *processdomain.Failure
			if out != nil || !errors.As(err, &failure) || failure.Unknown || child.cancels != signals {
				t.Error("unadmitted control became unknown or reached the child", out, err)
			}
			if operationClaimed(s.root, "cancel-busy") {
				t.Error("a refused control took a claim")
			}
			release()
			if err := awaitEnded(t, finished); err != nil {
				t.Fatal("busy refusal disturbed the original owner", err)
			}
			s.mutations().fixture().Gate().Lock()
			unknown := p.Process().Unknown
			s.mutations().fixture().Gate().Unlock()
			if unknown {
				t.Fatal("busy refusal poisoned the original operation")
			}
		})
	}
}

// The existing native double's Cancel hook defines an exact in-flight
// interleaving. No timing, native process, endpoint or provider is involved.
func TestConnectorProcessCancelOwnerChangeCannotRepairLostACK(t *testing.T) {
	for _, change := range []string{"revision", "root-unknown", "reconnect"} {
		t.Run(change, func(t *testing.T) {
			s, journal, child, launch := processWireFixture(t)
			start := processWireStarted(t, s)
			originalSlot := connectorSlotHandle(t, s)
			original := *connectorEndpointOf(t, s).current(t)
			revision := s.root.rootState().Revision()
			child.cancelIO = func() {
				switch change {
				case "revision":
					next := s.root.rootState().Revision() + 1
					s.root.guard.mu.Lock()
					s.root.rootState().SetRevision(next)
					s.root.guard.mu.Unlock()
				case "root-unknown":
					s.root.mu.Lock()
					s.root.rootState().SetUnknown(true)
					s.root.mu.Unlock()
				case "reconnect":
					connectorClose(t, s)
					connectorOpen(t, s, "cancel-successor", launch)
				}
			}
			out, err := s.cancelProcess(context.Background(), originalSlot, "cancel-original", start.OperationId, start.Handle)
			var failure *processdomain.Failure
			if out != nil || !errors.As(err, &failure) || !failure.Unknown || child.cancels != 1 {
				t.Fatal("late owner change disclosed original ACK", out, err)
			}
			// Restore the fixture's root fences. The original control attempt
			// remains consumed even if the surrounding authority looks healthy.
			s.root.guard.mu.Lock()
			s.root.rootState().SetRevision(revision)
			s.root.guard.mu.Unlock()
			s.root.mu.Lock()
			s.root.rootState().SetUnknown(false)
			s.root.mu.Unlock()
			child.cancelIO = nil
			if out, err := s.cancelProcess(context.Background(), originalSlot, "cancel-after-repair", start.OperationId, start.Handle); out != nil || !errors.As(err, &failure) || !failure.Unknown || child.cancels != 1 {
				t.Fatal("authority repair replayed or repaired lost ACK", out, err)
			}
			if change != "reconnect" {
				connectorClose(t, s)
				connectorOpen(t, s, "cancel-successor", launch)
			}
			// The wire results show a distinct connector (a new execution) with
			// identical host metadata (the same binding and launch input).
			if reopened := connectorEndpointOf(t, s).current(t); reopened.Execution == original.Execution || reopened.Endpoint.Binding != original.Endpoint.Binding {
				t.Fatal("fixture did not create a distinct connector with identical host metadata")
			}
			if out, err := s.cancelProcess(context.Background(), connectorSlotHandle(t, s), "cancel-reconnected", start.OperationId, start.Handle); out != nil || err == nil || err.Error() != "PROCESS_CONTROL_LIFETIME_MISMATCH" || child.cancels != 1 {
				t.Fatal("reconnected slot adopted uncertain control", out, err)
			}
			if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationId, processWindow{Handle: start.Handle}); out != nil || !errors.As(err, &failure) || !failure.Unknown || child.reads != 0 {
				t.Fatal("fresh admitted READ cleared lost cancellation ACK", out, err)
			}
			child.terminal = true
			collectionDone := processCollectionDone(s, start.OperationId)
			close(child.completed)
			awaitProcessCollectionDone(t, collectionDone)
			record := s.mutations().fixture().Records()[start.OperationId]
			// Nothing was published, so only the lost cancel answers a control
			// of the original slot as unknown.
			if out, err := s.cancelProcess(context.Background(), originalSlot, "cancel-after-collection", start.OperationId, start.Handle); out != nil || !errors.As(err, &failure) || !failure.Unknown || child.cancels != 1 {
				t.Fatal("collection cleared the lost cancellation ACK", out, err)
			}
			if !record.Process.Process().Unknown || record.Settled || record.Process.CollectionErr() == nil || child.reads != 0 ||
				child.spawns != 1 || journal.reserves != 1 || s.Commands().DrainProcesses(context.Background()) == nil {
				t.Fatal("later root completion erased uncertainty or repeated execution")
			}
		})
	}
}
