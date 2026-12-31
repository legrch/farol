package computerroot_test

import (
	"context"
	"strings"
	"testing"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Reuse the actual collector, connector admission and observation owners. The
// repository and physical workspace are memory doubles: the cold lifetime below
// qualifies their composition, not disk durability, native reconnect or launch.
func TestConnectorProcessPublicationReconnectAndColdLifetimeKeepOriginal(t *testing.T) {
	s, access, journal, child, input := connectorProcessFixture(t)
	originalSlot := connectorSlotHandle(t, s)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	intent, scope := journal.intent, journal.scope
	child.terminal, child.supervisor = true, processdomain.SupervisorExited
	// Replace the admitted connector after the original bytes were captured,
	// while publication still has no ACK. Completion remains backend-owned.
	publisher.after = func() {
		input.RuntimeId = "publication-successor"
		selectConnectorProcessSlot(t, s, access, input, "publication-successor")
	}
	collectionDone := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 1 || publisher.result == nil || publisher.result.Scope != scope || publisher.result.Intent != intent ||
		s.mutations().fixture().Records()[start.OperationID].Settled || connectorEndpointOf(t, s).current(t).Endpoint.Binding.RuntimeId != "publication-successor" {
		t.Fatal("connector replacement lost original publication or provenance")
	}
	// The successor reads the published output back from the journal.
	awaitProcessReleased(t, s, start.OperationID)
	request := processsvc.OutputCommand{Handle: start.Handle}
	out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, request)
	if err != nil || out == nil || out.State != processdomain.Exited || string(out.Observation.Stdout) != "saved" || string(out.Observation.Stderr) != "err" ||
		out.Observation.ExitCode == nil || *out.Observation.ExitCode != 7 || out.Observation.GroupCleanup != processdomain.CleanupUnverified || out.Observation.DescendantCleanup != processdomain.CleanupUnverified {
		t.Fatal("admitted successor lost retained output or promoted cleanup", out, err)
	}
	if out, err := s.observeProcess(context.Background(), originalSlot, start.OperationID, request); out != nil || err == nil {
		t.Fatal("publication restored original disclosure")
	}
	if out, err := s.cancelProcess(context.Background(), connectorSlotHandle(t, s), "successor-cancel", start.OperationID, start.Handle); out != nil || err == nil || err.Error() != "PROCESS_CONTROL_LIFETIME_MISMATCH" {
		t.Fatal("successor adopted original control", out, err)
	}
	if journal.reserves != 1 || child.spawns != 1 || child.reads != 1 || publisher.publishes != 1 {
		t.Fatal("reconnect repeated execution, capture or publication")
	}
	// Use exactly the collector's published value, rather than a separately
	// fabricated terminal. The independent root has no operation or child owner.
	cold, store, physical, current, coldRequest := storedProcessFixture(t)
	value := publisher.result.Clone()
	store.value = &value
	coldOut, err := readStoredFixture(cold, current, physical, coldRequest)
	if err != nil || coldOut == nil || string(coldOut.Observation.Stdout) != string(out.Observation.Stdout) || string(coldOut.Observation.Stderr) != string(out.Observation.Stderr) ||
		coldOut.State != out.State || coldOut.Observation.Supervisor != out.Observation.Supervisor || coldOut.Observation.GroupCleanup != out.Observation.GroupCleanup ||
		coldOut.Observation.DescendantCleanup != out.Observation.DescendantCleanup || coldOut.Observation.ExitCode == nil || *coldOut.Observation.ExitCode != *out.Observation.ExitCode {
		t.Fatal("cold root changed the published original result", coldOut, err)
	}
	if out, err := cold.cancelProcess(context.Background(), connectorSlotHandle(t, cold), "cold-cancel", start.OperationID, start.Handle); out != nil || err == nil || err.Error() != "PROCESS_UNAVAILABLE" {
		t.Fatal("cold result reconstructed control", out, err)
	}
	physical.seal.RootIdentity.Inode = "9"
	if out, err := readStoredFixture(cold, current, physical, coldRequest); out != nil || err == nil {
		t.Fatal("cold saved bytes bypassed a changed physical root", out, err)
	}
	if store.loads != 2 || store.reserves != 0 || physical.spawns != 0 || physical.reads != 0 || len(cold.mutations().fixture().Records()) != 0 {
		t.Fatal("cold read recreated execution or settlement")
	}
}

func TestConnectorProcessPublicationAuthorityChangesDoNotLosePrivateResult(t *testing.T) {
	for _, change := range []string{"withdrawal", "generation", "physical-root"} {
		t.Run(change, func(t *testing.T) {
			s, access, journal, child, _ := connectorProcessFixture(t)
			publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, child)
			intent, scope := journal.intent, journal.scope
			child.terminal, child.supervisor = true, processdomain.SupervisorExited
			guard := connectorSlotHandle(t, s).Attachment().Guard
			publisher.after = func() {
				switch change {
				case "withdrawal":
					guard.Close()
				case "generation":
					access.approval.Generation++
					access.PutApproval(access.approval)
				case "physical-root":
					child.seal.RootIdentity.Inode = "9"
				}
			}
			collectionDone := processCollectionDone(s, start.OperationID)
			close(child.completed)
			awaitProcessCollectionDone(t, collectionDone)
			if publisher.result == nil || publisher.result.Scope != scope || publisher.result.Intent != intent ||
				string(publisher.result.Observation.Stdout) != "saved" || s.mutations().fixture().Records()[start.OperationID].Settled {
				t.Fatal("late READ fence discarded private original output")
			}
			if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processsvc.OutputCommand{Handle: start.Handle}); out != nil || err == nil {
				t.Fatal("private retention bypassed current authority or physical root", out, err)
			}
			if publisher.publishes != 1 || child.reads != 1 || child.spawns != 1 || journal.reserves != 1 ||
				s.Commands().DrainProcesses(context.Background()) == nil || s.mutations().freezeForRetirement() == nil {
				t.Fatal("publication settled unverified cleanup or READ refusal repeated an effect")
			}
		})
	}
}
