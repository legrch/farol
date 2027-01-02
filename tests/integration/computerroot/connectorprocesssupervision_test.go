package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// These controlled child/repository values exercise the actual collector and
// current read guards; they do not qualify a native supervisor or public Shell.
func TestConnectorSupervisedResultPreservesFactsWithoutSettlingUnknownGroup(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	connectorClose(t, s)
	child.terminal, child.supervisor = true, process.SupervisorExited
	collectionDone := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 1 || publisher.result == nil || publisher.result.State() != process.Exited ||
		publisher.result.Observation.GroupCleanup != process.CleanupUnverified || publisher.result.Observation.DescendantCleanup != process.CleanupUnverified ||
		string(publisher.result.Observation.Stdout) != "saved" || child.spawns != 1 || journal.reserves != 1 || child.probes != 0 {
		t.Fatal("original supervised result was lost, replayed or promoted")
	}
	if s.Commands().DrainProcesses(context.Background()) == nil || s.mutations().freezeForRetirement() == nil {
		t.Fatal("known supervisor publication settled unverified group cleanup")
	}
}

func TestConnectorSupervisedResultUnknownCannotRetire(t *testing.T) {
	for _, fault := range []string{"supervisor-unknown", "supervisor-running", "completion", "publication"} {
		t.Run(fault, func(t *testing.T) {
			s, _, journal, child, _ := connectorProcessFixture(t)
			publisher := &connectorProcessPublisherDouble{
				connectorProcessJournalDouble: journal,
				s:                             s,
				digest:                        strings.Repeat("a", 64),
			}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, child)
			child.terminal, child.supervisor = true, process.SupervisorExited
			switch fault {
			case "supervisor-unknown":
				child.supervisor = process.SupervisorUnknown
			case "supervisor-running":
				child.supervisor = process.SupervisorRunning
			case "completion":
				child.completionErr = errors.New("unknown completion")
			case "publication":
				publisher.err = errors.New("lost original publication ACK")
			}
			collectionDone := processCollectionDone(s, start.OperationID)
			close(child.completed)
			awaitProcessCollectionDone(t, collectionDone)
			published := publisher.publishes
			child.supervisor, child.completionErr, publisher.err = process.SupervisorExited, nil, nil
			if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil {
				t.Fatal("fresh read erased an unknown original result")
			}
			if s.Commands().DrainProcesses(context.Background()) == nil || s.mutations().freezeForRetirement() == nil || publisher.publishes != published || child.spawns != 1 || journal.reserves != 1 {
				t.Fatal("unknown completion retired or replayed")
			}
		})
	}
}

func TestConnectorSupervisedResultColdReadPreservesCleanupAndCurrentAuthority(t *testing.T) {
	s, store, physical, current, request := storedProcessFixture(t)
	store.value.Observation.Supervisor = process.SupervisorExited
	store.value.Observation.GroupCleanup, store.value.Observation.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
	out, err := readStoredFixture(s, current, physical, request)
	if err != nil || out == nil || out.State != process.Exited || out.Observation.Supervisor != process.SupervisorExited ||
		out.Observation.GroupCleanup != process.CleanupUnverified || out.Observation.DescendantCleanup != process.CleanupUnverified || string(out.Observation.Stdout) != "saved" || *out.Observation.ExitCode != 7 {
		t.Fatal("retained result lost its independent cleanup facts", out, err)
	}
	connectorSlotHandle(t, s).Attachment().Guard.Close()
	if out, err := readStoredFixture(s, current, physical, request); out != nil || err == nil || store.loads != 1 {
		t.Fatal("stored result restored withdrawn READ authority")
	}
	if physical.spawns != 0 || physical.reads != 0 || store.reserves != 0 || ledgerSize(s.mutations()) != 0 {
		t.Fatal("cold read recreated execution or settlement")
	}
}

// factsAllowState puts one answer to the rule that the service applies before it
// answers. The wire adapter only translates, so it no longer judges the facts.
func factsAllowState(r process.Reading) bool {
	return r.Observation.Consistent(r.State)
}

func TestConnectorSupervisedResultWireKeepsIndependentStates(t *testing.T) {
	s, _, child, _ := processWireFixture(t)
	processWireStarted(t, s)
	child.terminal, child.supervisor = true, process.SupervisorExited
	out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
	var value wire.ComputerConnectorProcessResult
	if out.Status != "ok" || json.Unmarshal(out.Data, &value) != nil || wire.Validate("ComputerConnectorProcessResult", out.Data) != nil ||
		value.State != "exited" || value.SupervisorState == nil || *value.SupervisorState != "exited" || value.GroupCleanup != "unverified" || value.DescendantCleanup != "unverified" {
		t.Fatal("supervisor result crossed wire as confirmed cleanup", out)
	}
	read, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), "wire-process", processWindow{Handle: child.Handle()})
	if err != nil {
		t.Fatal(err)
	}
	if !factsAllowState(*read) {
		t.Fatal("the unchanged read is refused", read)
	}
	for _, change := range []func(*process.Reading){
		func(r *process.Reading) { r.Observation.Supervisor = "" },
		func(r *process.Reading) { r.Observation.Supervisor = process.SupervisorUnknown },
		func(r *process.Reading) { r.Observation.Supervisor = process.SupervisorRunning },
		func(r *process.Reading) { r.Observation.OutputDrained = false },
		func(r *process.Reading) { r.State = process.Terminal },
		func(r *process.Reading) {
			r.Observation.GroupCleanup, r.Observation.DescendantCleanup = process.CleanupConfirmed, process.CleanupConfirmed
		},
	} {
		bad := *read
		change(&bad)
		if factsAllowState(bad) {
			t.Fatal("contradictory completion accepted", bad)
		}
	}
}

func TestConnectorSupervisedProgressTraversesWire(t *testing.T) {
	s, _, child, _ := processWireFixture(t)
	processWireStarted(t, s)
	child.terminal, child.supervisor = true, process.SupervisorRunning
	response := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
	var value wire.ComputerConnectorProcessResult
	if response.Status != "ok" || json.Unmarshal(response.Data, &value) != nil || value.State != "running" || value.RootState != "exited" || value.SupervisorState == nil || *value.SupervisorState != "running" || value.GroupCleanup != "unverified" || value.DescendantCleanup != "unverified" {
		t.Fatalf("known supervisor progress did not cross the actual Go adapter: status=%s code=%s", response.Status, response.Code)
	}
}

func TestConnectorSupervisedProgressStillRejectsContradictions(t *testing.T) {
	s, _, child, _ := processWireFixture(t)
	processWireStarted(t, s)
	child.terminal, child.supervisor = true, process.SupervisorRunning
	read, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), "wire-process", processWindow{Handle: child.Handle()})
	if err != nil {
		t.Fatal(err)
	}
	if !factsAllowState(*read) {
		t.Fatal("the unchanged read is refused", read)
	}
	for _, change := range []func(*process.Reading){
		func(r *process.Reading) { r.Observation.Supervisor = "" },
		func(r *process.Reading) { r.Observation.Supervisor = process.SupervisorUnknown },
		func(r *process.Reading) { r.Observation.Supervisor = process.SupervisorExited },
		func(r *process.Reading) { r.Observation.Waited = false },
		func(r *process.Reading) { r.Observation.ExitCode = nil },
		func(r *process.Reading) { r.Observation.ExitSignal = 9 },
		func(r *process.Reading) { r.Observation.GroupCleanup = process.CleanupPending },
		func(r *process.Reading) { r.Observation.DescendantCleanup = process.CleanupPending },
		func(r *process.Reading) {
			r.Observation.Root = process.RootRunning
			r.Observation.Waited = false
			r.Observation.ExitCode = nil
		},
	} {
		bad := *read
		change(&bad)
		if factsAllowState(bad) {
			t.Fatal("contradictory supervisor progress accepted", bad)
		}
	}
	for _, drained := range []bool{false, true} {
		progress := *read
		progress.Observation.OutputDrained = drained
		out, err := processReadWire(connectorSlotHandle(t, s), processWireRead(t, s), &progress)
		if err != nil || out == nil || out.State != "running" || out.OutputDrained != drained {
			t.Fatal("drain progress did not survive the original supervisor wait", out, err)
		}
	}
}

// Collector settlement uses the positive group witness only; escaped descendants
// remain explicitly unverified. The child and publisher are controlled fixtures.
func TestConnectorSupervisedConfirmedGroupAllowsCurrentDrain(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal, child.supervisor, child.groupGone = true, process.SupervisorExited, true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	if publisher.publishes != 1 || publisher.result == nil || publisher.result.Observation.DescendantCleanup != process.CleanupUnverified ||
		s.Commands().DrainProcesses(context.Background()) != nil || s.mutations().freezeForRetirement() != nil {
		t.Fatal("confirmed group could not drain, or escaped descendants were promoted")
	}
}

// contradictoryFacts are ends that no process has. Each is made of a sound one.
var contradictoryFacts = map[string]func(*process.Observation){
	"exited root nobody waited for": func(o *process.Observation) { o.Waited = false },
	"exited supervisor, open output": func(o *process.Observation) {
		o.Supervisor, o.OutputDrained = process.SupervisorExited, false
	},
	"code and signal":            func(o *process.Observation) { o.ExitSignal = 1 },
	"exited root, cleanup to do": func(o *process.Observation) { o.GroupCleanup = process.CleanupPending },
	"running root with an end":   func(o *process.Observation) { o.Root = process.RootRunning },
}

func TestConnectorProcessReadAnswersContradictoryFactsAsUnknown(t *testing.T) {
	for name, change := range contradictoryFacts {
		t.Run("live/"+name, func(t *testing.T) {
			s, _, child, _ := processWireFixture(t)
			processWireStarted(t, s)
			child.terminal = true
			sound, err := child.Read(context.Background(), process.Window{})
			if err != nil {
				t.Fatal(err)
			}
			change(sound)
			child.paged = func(process.Window) (*process.Observation, error) { return sound, nil }
			out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
			if out.Status != "unknown" || len(out.Data) != 0 && string(out.Data) != "null" {
				t.Fatal(out.Status, string(out.Data))
			}
		})
		t.Run("retained/"+name, func(t *testing.T) {
			s, store, physical, current, request := storedProcessFixture(t)
			change(&store.value.Observation)
			out, err := readStoredFixture(s, current, physical, request)
			var refused *domain.ProcessFailure
			if out != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_OUTCOME_UNKNOWN" || !refused.Unknown {
				t.Fatal(out, err)
			}
		})
	}
}
