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
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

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
