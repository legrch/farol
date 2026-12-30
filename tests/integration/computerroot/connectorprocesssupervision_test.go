package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// These controlled child/repository values exercise the actual collector and
// current read guards; they do not qualify a native supervisor or public Shell.
func TestConnectorSupervisedResultPreservesFactsWithoutSettlingUnknownGroup(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	connectorClose(t, s)
	child.terminal, child.supervisor = true, processdomain.SupervisorExited
	collectionDone := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, collectionDone)
	if publisher.publishes != 1 || publisher.result == nil || publisher.result.State() != processdomain.Exited ||
		publisher.result.Observation.GroupCleanup != processdomain.CleanupUnverified || publisher.result.Observation.DescendantCleanup != processdomain.CleanupUnverified ||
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
			publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, child)
			child.terminal, child.supervisor = true, processdomain.SupervisorExited
			switch fault {
			case "supervisor-unknown":
				child.supervisor = processdomain.SupervisorUnknown
			case "supervisor-running":
				child.supervisor = processdomain.SupervisorRunning
			case "completion":
				child.completionErr = errors.New("unknown completion")
			case "publication":
				publisher.err = errors.New("lost original publication ACK")
			}
			collectionDone := processCollectionDone(s, start.OperationID)
			close(child.completed)
			awaitProcessCollectionDone(t, collectionDone)
			published := publisher.publishes
			child.supervisor, child.completionErr, publisher.err = processdomain.SupervisorExited, nil, nil
			if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processct.ReadRequest{Handle: start.Handle}); out != nil || err == nil {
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
	store.value.Observation.Supervisor = processdomain.SupervisorExited
	store.value.Observation.GroupCleanup, store.value.Observation.DescendantCleanup = processdomain.CleanupUnverified, processdomain.CleanupUnverified
	out, err := readStoredFixture(s, current, physical, request)
	if err != nil || out == nil || out.State != processct.Exited || out.Supervisor != processct.SupervisorExited ||
		out.GroupCleanup != processct.CleanupUnverified || out.DescendantCleanup != processct.CleanupUnverified || out.StdoutBase64 != "c2F2ZWQ=" || *out.ExitCode != 7 {
		t.Fatal("retained result lost its independent cleanup facts", out, err)
	}
	connectorSlotHandle(t, s).Attachment().Guard.Close()
	if out, err := readStoredFixture(s, current, physical, request); out != nil || err == nil || store.loads != 1 {
		t.Fatal("stored result restored withdrawn READ authority")
	}
	if physical.spawns != 0 || physical.reads != 0 || store.reserves != 0 || len(s.mutations().fixture().Records()) != 0 {
		t.Fatal("cold read recreated execution or settlement")
	}
}

// factsAllowState puts one answer to the rule that the service applies before it
// answers. The wire adapter only translates, so it no longer judges the facts.
func factsAllowState(r processct.ReadResponse) bool {
	return processsvc.Observation{Supervisor: processdomain.SupervisorState(r.Supervisor), Root: processdomain.RootState(r.RootState), Waited: r.RootWaited,
		ExitCode: r.ExitCode, ExitSignal: r.ExitSignal, OutputDrained: r.OutputDrained,
		GroupCleanup: processdomain.Cleanup(r.GroupCleanup), DescendantCleanup: processdomain.Cleanup(r.DescendantCleanup)}.Consistent(processsvc.State(r.State))
}

func TestConnectorSupervisedResultWireKeepsIndependentStates(t *testing.T) {
	s, _, child, _ := processWireFixture(t)
	processWireStarted(t, s)
	child.terminal, child.supervisor = true, processdomain.SupervisorExited
	out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
	var value wire.ComputerConnectorProcessResult
	if out.Status != "ok" || json.Unmarshal(out.Data, &value) != nil || wire.Validate("ComputerConnectorProcessResult", out.Data) != nil ||
		value.State != "exited" || value.SupervisorState == nil || *value.SupervisorState != "exited" || value.GroupCleanup != "unverified" || value.DescendantCleanup != "unverified" {
		t.Fatal("supervisor result crossed wire as confirmed cleanup", out)
	}
	read, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), "wire-process", processct.ReadRequest{Handle: child.Handle()})
	if err != nil {
		t.Fatal(err)
	}
	if !factsAllowState(*read) {
		t.Fatal("the unchanged read is refused", read)
	}
	for _, change := range []func(*processct.ReadResponse){
		func(r *processct.ReadResponse) { r.Supervisor = "" },
		func(r *processct.ReadResponse) { r.Supervisor = processct.SupervisorUnknown },
		func(r *processct.ReadResponse) { r.Supervisor = processct.SupervisorRunning },
		func(r *processct.ReadResponse) { r.OutputDrained = false },
		func(r *processct.ReadResponse) { r.State = processct.Terminal },
		func(r *processct.ReadResponse) {
			r.GroupCleanup, r.DescendantCleanup = processct.CleanupConfirmed, processct.CleanupConfirmed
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
	child.terminal, child.supervisor = true, processdomain.SupervisorRunning
	response := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
	var value wire.ComputerConnectorProcessResult
	if response.Status != "ok" || json.Unmarshal(response.Data, &value) != nil || value.State != "running" || value.RootState != "exited" || value.SupervisorState == nil || *value.SupervisorState != "running" || value.GroupCleanup != "unverified" || value.DescendantCleanup != "unverified" {
		t.Fatalf("known supervisor progress did not cross the actual Go adapter: status=%s code=%s", response.Status, response.Code)
	}
}

func TestConnectorSupervisedProgressStillRejectsContradictions(t *testing.T) {
	s, _, child, _ := processWireFixture(t)
	processWireStarted(t, s)
	child.terminal, child.supervisor = true, processdomain.SupervisorRunning
	read, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), "wire-process", processct.ReadRequest{Handle: child.Handle()})
	if err != nil {
		t.Fatal(err)
	}
	if !factsAllowState(*read) {
		t.Fatal("the unchanged read is refused", read)
	}
	for _, change := range []func(*processct.ReadResponse){
		func(r *processct.ReadResponse) { r.Supervisor = "" },
		func(r *processct.ReadResponse) { r.Supervisor = processct.SupervisorUnknown },
		func(r *processct.ReadResponse) { r.Supervisor = processct.SupervisorExited },
		func(r *processct.ReadResponse) { r.RootWaited = false },
		func(r *processct.ReadResponse) { r.ExitCode = nil },
		func(r *processct.ReadResponse) { r.ExitSignal = 9 },
		func(r *processct.ReadResponse) { r.GroupCleanup = processct.CleanupPending },
		func(r *processct.ReadResponse) { r.DescendantCleanup = processct.CleanupPending },
		func(r *processct.ReadResponse) {
			r.RootState = processct.RootRunning
			r.RootWaited = false
			r.ExitCode = nil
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
		progress.OutputDrained = drained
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
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, child)
	child.terminal, child.supervisor, child.groupGone = true, processdomain.SupervisorExited, true
	done := processCollectionDone(s, start.OperationID)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	if publisher.publishes != 1 || publisher.result == nil || publisher.result.Observation.DescendantCleanup != processdomain.CleanupUnverified ||
		s.Commands().DrainProcesses(context.Background()) != nil || s.mutations().freezeForRetirement() != nil {
		t.Fatal("confirmed group could not drain, or escaped descendants were promoted")
	}
}

// contradictoryFacts are ends that no process has. Each is made of a sound one.
var contradictoryFacts = map[string]func(*processsvc.Observation){
	"exited root nobody waited for": func(o *processsvc.Observation) { o.Waited = false },
	"exited supervisor, open output": func(o *processsvc.Observation) {
		o.Supervisor, o.OutputDrained = processdomain.SupervisorExited, false
	},
	"code and signal":            func(o *processsvc.Observation) { o.ExitSignal = 1 },
	"exited root, cleanup to do": func(o *processsvc.Observation) { o.GroupCleanup = processdomain.CleanupPending },
	"running root with an end":   func(o *processsvc.Observation) { o.Root = processdomain.RootRunning },
}

func TestConnectorProcessReadAnswersContradictoryFactsAsUnknown(t *testing.T) {
	for name, change := range contradictoryFacts {
		t.Run("live/"+name, func(t *testing.T) {
			s, _, child, _ := processWireFixture(t)
			processWireStarted(t, s)
			child.terminal = true
			sound, err := child.Read(context.Background(), client.Window{})
			if err != nil {
				t.Fatal(err)
			}
			change(sound)
			child.paged = func(client.Window) (*processsvc.Observation, error) { return sound, nil }
			out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
			if out.Status != "unknown" || len(out.Data) != 0 && string(out.Data) != "null" {
				t.Fatal(out.Status, string(out.Data))
			}
		})
		t.Run("retained/"+name, func(t *testing.T) {
			s, store, physical, current, request := storedProcessFixture(t)
			change(&store.value.Observation)
			out, err := readStoredFixture(s, current, physical, request)
			var refused *processct.Failure
			if out != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_OUTCOME_UNKNOWN" || refused.Outcome != "outcome_unknown" {
				t.Fatal(out, err)
			}
		})
	}
}
