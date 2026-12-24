package container

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// Existing root and current connector owners, with an explicit publication
// double. Durable/native storage and actual child settlement are not qualified.
type connectorProcessPublisherDouble struct {
	*connectorProcessJournalDouble
	s         *computerConnector
	result    *processsvc.TerminalResult
	publishes int
	after     func()
	err       error
	digest    string
}

// Explicit guarded capture is a test-only interleaving driver. Production uses
// the started child's lifecycle collector; external Read never publishes.
func (s *computerConnector) retainProcess(ctx context.Context, slot *connectordesktop.Slot, operation string) (string, error) {
	current, err := s.processObservation(ctx, slot)
	if err != nil {
		return "", err
	}
	record, snapshot := processSnapshot(s, operation)
	if record == nil || record.Process == nil || snapshot.Service == nil {
		return "", connectorProcessRefusal("PROCESS_UNAVAILABLE")
	}
	service, workspace := snapshot.Service, snapshot.Workspace
	return s.retainProcessResult(ctx, operation, record, func(ctx context.Context) (*processsvc.TerminalResult, error) {
		out, err := service.CaptureTerminal(ctx, processsvc.CaptureTerminalCommand{Current: current, Workspace: workspace})
		if err != nil {
			return nil, err
		}
		return &out.Terminal, nil
	})
}

// processSnapshot takes operation's record and one snapshot of its process
// attempt under the ledger gate. A live collector writes the attempt under
// that gate, so a helper reads it only here and uses the copies after.
func processSnapshot(s *computerConnector, operation string) (*settingsMutationOperation, processsvc.Fixture) {
	s.mutations().fixture().Gate().Lock()
	defer s.mutations().fixture().Gate().Unlock()
	record := s.mutations().fixture().Records()[operation]
	if record == nil || record.Process == nil {
		return record, processsvc.Fixture{}
	}
	return record, processsvc.Inspect(record.Process)
}

func (p *connectorProcessPublisherDouble) PublishProcessTerminal(_ context.Context, result processsvc.TerminalResult) (string, error) {
	if !p.s.mutations().fixture().TryLock() {
		return "", errors.New("publication under ledger gate")
	}
	p.s.mutations().fixture().Gate().Unlock()
	if !connectorGuardFree(p.s) {
		return "", errors.New("publication under current host gate")
	}
	p.publishes++
	if !processsvc.ValidTerminalResult(result) || result.Intent != p.intent || result.Scope != p.scope {
		return "", errors.New("crossed original result")
	}
	copy := result.Clone()
	p.result = &copy
	if p.after != nil {
		p.after()
	}
	return p.digest, p.err
}

func TestConnectorProcessTerminalKnownPublicationSettlesOriginal(t *testing.T) {
	s, _, journal, native, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, native)
	// A running capture is read-only and does not consume a publication attempt.
	if digest, err := s.retainProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID); digest != "" || err == nil || publisher.publishes != 0 {
		t.Fatal("running result published", digest, err)
	}
	native.terminal = true
	digest, err := s.retainProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID)
	if err != nil || digest != publisher.digest || publisher.publishes != 1 || publisher.result == nil || string(publisher.result.Observation.Stdout) != "saved" || string(publisher.result.Observation.Stderr) != "err" {
		t.Fatal("known original terminal missing", digest, err)
	}
	if digest, err := s.retainProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID); digest != "" || err == nil || publisher.publishes != 1 {
		t.Fatal("publication repeated", digest, err)
	}
	if s.mutations().freezeForRetirement() != nil || native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("known result not settled or start repeated")
	}
}

func TestConnectorProcessTerminalLostAndLatePublicationRemainUnsettled(t *testing.T) {
	for _, fault := range []string{"lost-ack", "cancelled-caller", "bad-digest", "freeze-during-publication", "withdraw-before-capture"} {
		t.Run(fault, func(t *testing.T) {
			s, _, journal, native, _ := connectorProcessFixture(t)
			publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
			s.mutations().dependencies.Repository = publisher
			start := startConnectorProcessFixture(t, s, native)
			native.terminal = true
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "lost-ack":
				publisher.err = errors.New("controlled lost ACK after saved bytes")
			case "cancelled-caller":
				publisher.after = cancel
			case "bad-digest":
				publisher.digest = "invalid"
			case "freeze-during-publication":
				publisher.after = func() {
					if s.mutations().freezeForRetirement() == nil {
						t.Fatal("publication pending but retirement passed")
					}
				}
			case "withdraw-before-capture":
				connectorSlotHandle(t, s).Attachment().Guard.Close()
			}
			digest, err := s.retainProcess(ctx, connectorSlotHandle(t, s), start.OperationID)
			if digest != "" || err == nil {
				t.Fatal("lost/denied publication passed", digest, err)
			}
			// Valid-looking saved bytes and a fresh caller do not retry the
			// original lost publication, even before retirement freezes the ledger.
			publisher.err, publisher.after, publisher.digest = nil, nil, strings.Repeat("a", 64)
			if digest, err := s.retainProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID); digest != "" || err == nil || publisher.publishes > 1 {
				t.Fatal("later valid-looking bytes retried publication", digest, err)
			}
			if s.mutations().freezeForRetirement() == nil {
				t.Fatal("unknown retirement upgraded")
			}
			if fault == "withdraw-before-capture" {
				if publisher.publishes != 0 || native.reads != 0 {
					t.Fatal("withdrawn capture performed IO")
				}
			} else if _, snapshot := processSnapshot(s, start.OperationID); publisher.publishes != 1 || snapshot.Result == nil {
				t.Fatal("original memory result lost")
			}
		})
	}
}

// connectorProcessStoreDouble reads back what it published. fault and change
// stand for a store that fails or answers something else.
type connectorProcessStoreDouble struct {
	*connectorProcessPublisherDouble
	fault  error
	gone   bool
	change func(*processsvc.TerminalResult)
}

func (d *connectorProcessStoreDouble) LoadProcessTerminal(context.Context, mutation.Identity) (*processsvc.TerminalResult, error) {
	if d.fault != nil || d.gone || d.result == nil {
		return nil, d.fault
	}
	copy := d.result.Clone()
	if d.change != nil {
		d.change(&copy)
	}
	return &copy, nil
}

func connectorProcessStoreFixture(t *testing.T) (*computerConnector, *connectorProcessStoreDouble, *connectorProcessNativeDouble) {
	t.Helper()
	s, _, journal, child, _ := connectorProcessFixture(t)
	store := &connectorProcessStoreDouble{connectorProcessPublisherDouble: &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}}
	s.mutations().dependencies.Repository = store
	s.AuditFilter = func(value string) (string, error) { return value, nil }
	child.stdoutData, child.stderrData = []byte("alpha-out"), []byte("alpha-err")
	return s, store, child
}

// awaitProcessReleased waits for the attempt to leave its output to the store.
func awaitProcessReleased(t *testing.T, s *computerConnector, operation string) processsvc.Fixture {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, snapshot := processSnapshot(s, operation); snapshot.Service == nil {
			return snapshot
		}
		if time.Now().After(deadline) {
			t.Fatal("the published output is still held")
		}
	}
}

// Once a command is published, its output is in the store only: a read answers
// the same bytes from there, and says so when it cannot.
func TestConnectorProcessReleasesPublishedOutput(t *testing.T) {
	s, store, child := connectorProcessStoreFixture(t)
	ctx := context.Background()
	start, err := s.startProcessWithAudit(ctx, connectorSlotHandle(t, s), "released", "call", child.selectLaunch, processsvc.ProjectAuditCommand("git status", s.AuditFilter))
	if err != nil || start == nil {
		t.Fatal("process did not start", err)
	}
	read := func() (*processct.ReadResponse, error) {
		return s.observeProcess(ctx, connectorSlotHandle(t, s), "released", processct.ReadRequest{Handle: start.Handle})
	}
	child.terminal = true
	before, err := read()
	if err != nil || before == nil {
		t.Fatal("live read", err)
	}
	done := processCollectionDone(s, "released")
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	kept := awaitProcessReleased(t, s, "released")
	if kept.Result == nil || kept.Result.Observation.Stdout != nil || kept.Result.Observation.Stderr != nil {
		t.Fatal("output still held", kept.Result)
	}
	reads := child.reads
	after, err := read()
	if err != nil || !reflect.DeepEqual(before, after) || child.reads != reads {
		t.Fatalf("read after release: %+v %v, was %+v", after, err, before)
	}
	build, runtime := store.scope.Host.BuildID, store.scope.Host.RuntimeID
	if end := string(processEndBytes(t, s, "released", build, runtime)); !strings.Contains(end, `"text":"alpha-out"`) || !strings.Contains(end, `"text":"alpha-err"`) || !strings.Contains(end, `"text":"git status"`) || !strings.Contains(end, `"exitCode":7`) {
		t.Fatal("audit details lost", end)
	}
	var refused *processct.Failure
	if out, err := s.cancelProcess(ctx, connectorSlotHandle(t, s), "released-cancel", "released", start.Handle); out != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_ALREADY_EXITED" {
		t.Fatal("cancel of an exited command", out, err)
	}
	for name, fault := range map[string]func(){
		"unreadable": func() { store.fault = errors.New("controlled unreadable store") },
		"missing":    func() { store.gone = true },
		"other output": func() {
			store.change = func(r *processsvc.TerminalResult) { r.Observation.Stdout[0] = 'A' }
		},
		"no output": func() {
			store.change = func(r *processsvc.TerminalResult) {
				r.Observation.Stdout, r.Observation.StdoutBytes, r.Observation.StdoutNext = nil, 0, 0
			}
		},
	} {
		store.fault, store.gone, store.change = nil, false, nil
		fault()
		if out, err := read(); out != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_OUTCOME_UNKNOWN" {
			t.Fatal(name, out, err)
		}
	}
	if err := s.mutations().freezeForRetirement(); err != nil {
		t.Fatal("a released command held retirement", err)
	}
}

// An unpublished command keeps its output: nothing else holds it.
func TestConnectorProcessKeepsUnpublishedOutput(t *testing.T) {
	s, store, child := connectorProcessStoreFixture(t)
	store.err = errors.New("controlled lost ACK")
	if _, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "unpublished", "call", child.selectLaunch); err != nil {
		t.Fatal(err)
	}
	child.terminal = true
	done := processCollectionDone(s, "unpublished")
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	_, kept := processSnapshot(s, "unpublished")
	if kept.Service == nil || kept.Result == nil || string(kept.Result.Observation.Stdout) != "alpha-out" {
		t.Fatal("unpublished output released", kept.Result)
	}
}
