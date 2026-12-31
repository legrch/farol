package computerroot_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
)

// Existing root and current connector owners, with an explicit publication
// double. Durable/native storage and actual child settlement are not qualified.
type connectorProcessPublisherDouble struct {
	*connectorProcessJournalDouble
	s         *computerConnector
	result    *processdomain.Completion
	publishes int
	after     func()
	err       error
	digest    string
}

// processState is what an attempt shows of its original result.
type processState struct {
	// Service and Released are the ledger facts of the engine and its output.
	Service, Released bool
	Publication       string
	CollectionErr     error
	Result            *processdomain.Completion
}

// completeProcess signals the original child and waits for its single collector.
func completeProcess(t *testing.T, s *computerConnector, child *connectorProcessNativeDouble, operation string) processState {
	t.Helper()
	done := processCollectionDone(s, operation)
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	_, snapshot := processSnapshot(s, operation)
	return snapshot
}

// processSnapshot takes operation's record and one snapshot of its process
// attempt under the ledger gate. A live collector writes the attempt under
// that gate, so a helper reads it only here and uses the copies after.
func processSnapshot(s *computerConnector, operation string) (*settingsMutationOperation, processState) {
	s.mutations().fixture().Gate().Lock()
	defer s.mutations().fixture().Gate().Unlock()
	record := s.mutations().fixture().Records()[operation]
	if record == nil || record.Process == nil {
		return record, processState{}
	}
	p, facts := record.Process, record.Process.Process()
	return record, processState{Service: facts.Service, Released: facts.Released, Publication: p.Publication(), CollectionErr: p.CollectionErr(), Result: p.Result()}
}

func (p *connectorProcessPublisherDouble) PublishProcessTerminal(_ context.Context, result processdomain.Completion) (string, error) {
	if !ledgerGateFree(p.s) {
		return "", errors.New("publication under ledger gate")
	}
	if !connectorGuardFree(p.s) {
		return "", errors.New("publication under current host gate")
	}
	p.publishes++
	if !result.Valid() || result.Intent != p.intent || result.Scope != p.scope {
		return "", errors.New("crossed original result")
	}
	copy := result.Clone()
	p.result = &copy
	if p.after != nil {
		p.after()
	}
	return p.digest, p.err
}

// LoadProcessTerminal reads back what was published, the lost acknowledgement
// of it included, for the identity it was published under alone.
func (p *connectorProcessPublisherDouble) LoadProcessTerminal(_ context.Context, id mutation.Identity) (*processdomain.Completion, error) {
	if p.result == nil || id != publishedIdentity(p.result) {
		return nil, nil
	}
	copy := p.result.Clone()
	return &copy, nil
}

func publishedIdentity(result *processdomain.Completion) mutation.Identity {
	return mutation.Identity{Scope: mutation.ScopeConnector, OperationID: result.Intent.OperationID,
		OwnerID: result.Scope.OwnerID, ProfileID: result.Scope.Host.ProfileID, ComputerID: result.Scope.ComputerID}
}

func (p *connectorProcessPublisherDouble) LoadProcessOutput(ctx context.Context, id mutation.Identity, publication string, chunks []processdomain.OutputChunk) ([][]byte, error) {
	result, err := p.LoadProcessTerminal(ctx, id)
	return p.output(result, err, publication, chunks)
}

// output cuts the chunks out of a loaded result published with this digest.
func (p *connectorProcessPublisherDouble) output(result *processdomain.Completion, err error, publication string, chunks []processdomain.OutputChunk) ([][]byte, error) {
	if err != nil || result == nil || publication != p.digest {
		return nil, errors.Join(err, errors.New("no such output"))
	}
	out := make([][]byte, len(chunks))
	for i, c := range chunks {
		data := map[string][]byte{"stdout": result.Observation.Stdout, "stderr": result.Observation.Stderr}[c.Stream]
		if c.Offset+uint64(c.Bytes) > uint64(len(data)) {
			return nil, errors.New("no such chunk")
		}
		out[i] = data[c.Offset : c.Offset+uint64(c.Bytes)]
	}
	return out, nil
}

func TestConnectorProcessTerminalKnownPublicationSettlesOriginal(t *testing.T) {
	s, _, journal, native, _ := connectorProcessFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	start := startConnectorProcessFixture(t, s, native)
	if _, snapshot := processSnapshot(s, start.OperationID); snapshot.Result != nil || publisher.publishes != 0 {
		t.Fatal("running result published")
	}
	native.terminal = true
	snapshot := completeProcess(t, s, native, start.OperationID)
	if snapshot.CollectionErr != nil || snapshot.Publication != publisher.digest || publisher.publishes != 1 || publisher.result == nil || string(publisher.result.Observation.Stdout) != "saved" || string(publisher.result.Observation.Stderr) != "err" {
		t.Fatal("known original terminal missing", snapshot.Publication, snapshot.CollectionErr)
	}
	if s.mutations().freezeForRetirement() != nil || native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("known result not settled or start repeated")
	}
}

// The journal double holds a result for its own identity alone, so a readback
// that asks for another one is seen by the tests that use it.
func TestAPublishedOutputIsReadUnderItsOwnIdentityAlone(t *testing.T) {
	s, store, child := connectorProcessStoreFixture(t)
	start := startConnectorProcessFixture(t, s, child)
	child.terminal = true
	if snapshot := completeProcess(t, s, child, start.OperationID); snapshot.Publication != store.digest {
		t.Fatal("missing publication", snapshot.CollectionErr)
	}
	awaitProcessReleased(t, s, start.OperationID)
	own := publishedIdentity(store.result)
	if _, err := store.LoadProcessOutput(context.Background(), own, store.digest, nil); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*mutation.Identity){
		"operation": func(id *mutation.Identity) { id.OperationID = "other" },
		"owner":     func(id *mutation.Identity) { id.OwnerID = "other" },
		"profile":   func(id *mutation.Identity) { id.ProfileID = "other" },
		"computer":  func(id *mutation.Identity) { id.ComputerID = "other" },
	} {
		other := own
		change(&other)
		if out, err := store.LoadProcessOutput(context.Background(), other, store.digest, nil); out != nil || err == nil {
			t.Error(name, out, err)
		}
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
			switch fault {
			case "lost-ack":
				publisher.err = errors.New("controlled lost ACK after saved bytes")
			case "cancelled-caller":
				publisher.after = s.Cancel
			case "bad-digest":
				publisher.digest = "invalid"
			case "freeze-during-publication":
				publisher.after = func() {
					if s.mutations().freezeForRetirement() == nil {
						t.Error("publication pending but retirement passed")
					}
				}
			case "withdraw-before-capture":
				connectorSlotHandle(t, s).Attachment().Guard.Close()
			}
			snapshot := completeProcess(t, s, native, start.OperationID)
			if fault == "withdraw-before-capture" {
				if snapshot.Publication != publisher.digest || publisher.publishes != 1 || native.reads != 1 {
					t.Fatal("connector withdrawal interrupted owned retention")
				}
				if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil || native.reads != 1 {
					t.Fatal("withdrawn read disclosed retained output", err)
				}
				return
			}
			if snapshot.Publication != "" || snapshot.CollectionErr == nil || publisher.publishes != 1 || snapshot.Result == nil {
				t.Fatal("lost publication settled or original memory result lost", snapshot.CollectionErr)
			}
			publisher.err, publisher.after, publisher.digest = nil, nil, strings.Repeat("a", 64)
			if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil || publisher.publishes != 1 {
				t.Fatal("later valid-looking bytes retried publication", err)
			}
			if s.mutations().freezeForRetirement() == nil {
				t.Fatal("unknown retirement upgraded")
			}
		})
	}
}

// connectorProcessStoreDouble counts what is read back. fault and change stand
// for a store that fails or answers something else.
type connectorProcessStoreDouble struct {
	*connectorProcessPublisherDouble
	fault  error
	gone   bool
	change func(*processdomain.Completion)
	loads  int
}

func (d *connectorProcessStoreDouble) LoadProcessTerminal(ctx context.Context, id mutation.Identity) (*processdomain.Completion, error) {
	d.loads++
	if d.fault != nil || d.gone {
		return nil, d.fault
	}
	result, err := d.connectorProcessPublisherDouble.LoadProcessTerminal(ctx, id)
	if result != nil && d.change != nil {
		d.change(result)
	}
	return result, err
}

func (d *connectorProcessStoreDouble) LoadProcessOutput(ctx context.Context, id mutation.Identity, publication string, chunks []processdomain.OutputChunk) ([][]byte, error) {
	result, err := d.LoadProcessTerminal(ctx, id)
	return d.output(result, err, publication, chunks)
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

// processAttempt is the attempt of one command of a connector of its own,
// which bring leaves in the state a test asks for.
func processAttempt(t *testing.T, bring func(*computerConnector, *processWireNative, *connectorProcessPublisherDouble)) *commandcap.Attempt {
	t.Helper()
	s, journal, n, _ := processWireFixture(t)
	publisher := &connectorProcessPublisherDouble{connectorProcessJournalDouble: journal, s: s, digest: strings.Repeat("a", 64)}
	s.mutations().dependencies.Repository = publisher
	processWireStarted(t, s)
	bring(s, n, publisher)
	record, _ := processSnapshot(s, "wire-process")
	return record.Process
}

// lostPublicationAttempt is the attempt of a command whose result was stored
// without an acknowledgement.
func lostPublicationAttempt(t *testing.T) *commandcap.Attempt {
	t.Helper()
	return processAttempt(t, func(s *computerConnector, n *processWireNative, publisher *connectorProcessPublisherDouble) {
		publisher.err = errors.New("saved bytes with lost ACK")
		n.terminal = true
		completeProcess(t, s, n.connectorProcessNativeDouble, "wire-process")
	})
}

// awaitProcessReleased waits for the attempt to leave its output to the store.
func awaitProcessReleased(t *testing.T, s *computerConnector, operation string) processState {
	t.Helper()
	// The release waits for the audit details to be projected from the output,
	// which takes as long as the machine needs: seconds under -race with other
	// packages beside it. So it has the bound of a held owner.
	for deadline := time.Now().Add(ownerBound); ; time.Sleep(time.Millisecond) {
		if _, snapshot := processSnapshot(s, operation); snapshot.Released {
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
	start, err := s.startProcessWithAudit(ctx, connectorSlotHandle(t, s), "released", "call", child.selectLaunch, "git status")
	if err != nil || start == nil {
		t.Fatal("process did not start", err)
	}
	read := func() (*processdomain.Reading, error) {
		return s.observeProcess(ctx, connectorSlotHandle(t, s), "released", processWindow{Handle: start.Handle})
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
	var refused *processdomain.Failure
	if out, err := s.cancelProcess(ctx, connectorSlotHandle(t, s), "released-cancel", "released", start.Handle); out != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_ALREADY_EXITED" {
		t.Fatal("cancel of an exited command", out, err)
	}
	loads := store.loads
	for name, request := range map[string]processWindow{
		"PROCESS_HANDLE_MISMATCH": {Handle: "another-child"},
		"PROCESS_INPUT_INVALID":   {Handle: start.Handle, StdoutOffset: 100},
	} {
		if out, err := s.observeProcess(ctx, connectorSlotHandle(t, s), "released", request); out != nil || !errors.As(err, &refused) || refused.Code != name || store.loads != loads {
			t.Fatal("refused after the store was read", name, out, err)
		}
	}
	for name, fault := range map[string]func(){
		"unreadable": func() { store.fault = errors.New("controlled unreadable store") },
		"missing":    func() { store.gone = true },
		"other output": func() {
			store.change = func(r *processdomain.Completion) { r.Observation.Stdout[0] = 'A' }
		},
		"no output": func() {
			store.change = func(r *processdomain.Completion) {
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
	if !kept.Service || kept.Released || kept.Result == nil || string(kept.Result.Observation.Stdout) != "alpha-out" {
		t.Fatal("unpublished output released", kept.Result)
	}
}

// connectorProcessRealStore is the mutation repository itself, counting the
// reservation the native double asks about before it spawns.
type connectorProcessRealStore struct {
	*mutationrepo.Repository
	journal *connectorProcessJournalDouble
}

func (s connectorProcessRealStore) ConnectorProcessReservation(scope processdomain.ConnectorScope) (repo.ProcessReservation, error) {
	inner, err := s.Repository.ConnectorProcessReservation(scope)
	s.journal.scope = scope
	return connectorProcessRealReservation{inner, s.journal}, err
}

type connectorProcessRealReservation struct {
	inner   repo.ProcessReservation
	journal *connectorProcessJournalDouble
}

func (r connectorProcessRealReservation) Reserve(ctx context.Context, intent processdomain.Intent) (*repo.ProcessReceipt, error) {
	r.journal.reserves++
	r.journal.intent = intent
	return r.inner.Reserve(ctx, intent)
}

// cancelledAfter is a request that is cancelled once it has been asked so many
// times whether it was: the way a write ends unconfirmed here.
type cancelledAfter struct {
	context.Context
	asked, limit int
}

func (c *cancelledAfter) Err() error {
	if c.asked++; c.asked > c.limit {
		return context.Canceled
	}
	return nil
}

func disposableMutations(t *testing.T) (string, *mutationrepo.Repository) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	records := filepath.Join(root, "mutations")
	if err := errors.Join(os.Chmod(root, 0700), os.Mkdir(records, 0700)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		t.Fatal(err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	real, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: root, Device: uint64(stat.Dev), Inode: stat.Ino, OwnerUID: uint32(os.Geteuid())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = real.Close() })
	return records, real
}

// numbered is output in which every window differs from every other.
func numbered(mark string, size int) []byte {
	var out bytes.Buffer
	for n := 0; out.Len() < size; n++ {
		fmt.Fprintf(&out, "%s %07d\n", mark, n)
	}
	return out.Bytes()[:size]
}

// A released command is read from the real journal as it was read from memory,
// also after an unrelated write left the journal fenced, and it takes from the
// store only what the window needs.
func TestConnectorProcessReleasedOutputFromTheJournal(t *testing.T) {
	s, _, journal, child, _ := connectorProcessFixture(t)
	records, real := disposableMutations(t)
	s.mutations().dependencies.Repository = connectorProcessRealStore{real, journal}
	// The release projects the output before it lets go of it: holding the
	// filter holds the release.
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	s.AuditFilter = func(value string) (string, error) {
		if strings.Contains(value, "omega ") {
			<-held
		}
		return value, nil
	}
	// The details withhold a stream over 64 KiB without filtering it, so the
	// filter sees the smaller one.
	stdout, stderr := numbered("alpha", 150_000), numbered("omega", 60_000)
	child.terminal = true
	child.paged = func(window client.Window) (*processdomain.Observation, error) {
		page := func(data []byte, from uint64) ([]byte, uint64) {
			from = min(from, uint64(len(data)))
			to := min(from+processdomain.WindowBytes, uint64(len(data)))
			return bytes.Clone(data[from:to]), to
		}
		code := 7
		out := &processdomain.Observation{Handle: child.Handle(), Root: processdomain.RootExited, Waited: true, ExitCode: &code,
			GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupConfirmed, OutputDrained: true,
			StdoutOffset: window.StdoutOffset, StderrOffset: window.StderrOffset, StdoutBytes: uint64(len(stdout)), StderrBytes: uint64(len(stderr))}
		out.Stdout, out.StdoutNext = page(stdout, window.StdoutOffset)
		out.Stderr, out.StderrNext = page(stderr, window.StderrOffset)
		return out, nil
	}
	ctx := context.Background()
	start, err := s.startProcess(ctx, connectorSlotHandle(t, s), "journaled", "call", child.selectLaunch)
	if err != nil || start == nil {
		t.Fatal("process did not start", err)
	}
	done := processCollectionDone(s, "journaled")
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	slot := connectorSlotHandle(t, s)
	read := func(out, errs uint64) (*processdomain.Reading, error) {
		window, err := s.observeProcess(ctx, slot, "journaled", processWindow{Handle: start.Handle, StdoutOffset: out, StderrOffset: errs})
		if window != nil {
			// The wire spells an empty stream and an absent one alike.
			window.Observation.Stdout = append([]byte(nil), window.Observation.Stdout...)
			window.Observation.Stderr = append([]byte(nil), window.Observation.Stderr...)
		}
		return window, err
	}
	offsets := [][2]uint64{{0, 0}, {1, 1}, {32_767, 32_767}, {32_768, 32_768}, {65_535, 59_999}, {65_536, 32_767}, {100_000, 60_000}, {149_999, 0}, {150_000, 60_000}}
	before := make([]*processdomain.Reading, len(offsets))
	for i, at := range offsets {
		if before[i], err = read(at[0], at[1]); err != nil {
			t.Fatal("read before release", at, err)
		}
	}
	if _, snapshot := processSnapshot(s, "journaled"); !snapshot.Service || snapshot.Released {
		t.Fatal("the release was not held")
	}
	compare := func(stage string) {
		t.Helper()
		for i, at := range offsets {
			after, err := read(at[0], at[1])
			if err != nil || !reflect.DeepEqual(before[i], after) {
				t.Fatal(stage, at, err)
			}
		}
	}
	// Reads go on while the output leaves memory.
	stop, failed := make(chan struct{}), make(chan error, 1)
	var reader sync.WaitGroup
	reader.Go(func() {
		for n := 0; ; n++ {
			select {
			case <-stop:
				return
			default:
			}
			i := n % len(offsets)
			after, err := read(offsets[i][0], offsets[i][1])
			if err != nil || !reflect.DeepEqual(before[i], after) {
				failed <- fmt.Errorf("concurrent read %v: %w", offsets[i], err)
				return
			}
		}
	})
	release()
	awaitProcessReleased(t, s, "journaled")
	close(stop)
	reader.Wait()
	select {
	case err := <-failed:
		t.Fatal(err)
	default:
	}
	compare("after release")
	// An unrelated write ends unconfirmed and fences the journal.
	unrelated, err := mutation.NewPrepared(mutation.Binding{Identity: mutation.Identity{OperationID: "unrelated", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant"}, WorkspaceID: "work", RequestDigest: strings.Repeat("a", 64)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := real.Admit(&cancelledAfter{Context: ctx, limit: 2}, unrelated); err == nil {
		t.Fatal("the write was confirmed")
	}
	identity := mutation.Identity{Scope: mutation.ScopeConnector, OperationID: "journaled", OwnerID: journal.scope.OwnerID, ProfileID: journal.scope.Host.ProfileID, ComputerID: journal.scope.ComputerID}
	if result, err := real.LoadProcessTerminal(ctx, identity); err == nil || result != nil {
		t.Fatal("a cold read passed the fence", err)
	}
	compare("after an unrelated uncertain write")
	// The last chunk of one stream is damaged: only the windows that hold it
	// are lost.
	damageChunk(t, records, "stdout", 131_072)
	for _, at := range offsets {
		after, err := read(at[0], at[1])
		needed := at[0] < 150_000 && at[0]+processdomain.WindowBytes > 131_072
		var refused *processdomain.Failure
		if needed && (after != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_OUTCOME_UNKNOWN") {
			t.Fatal("a damaged chunk answered", at, err)
		}
		if !needed && err != nil {
			t.Fatal("a window took a chunk it does not hold", at, err)
		}
	}
}

// damageChunk spoils the stored chunk of one stream at one offset.
func damageChunk(t *testing.T, records, stream string, offset uint64) {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(records, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var stored struct {
			Kind   string
			Record struct {
				Stream string
				Offset uint64
			}
		}
		if json.Unmarshal(raw, &stored) == nil && stored.Kind == "workspace_connector_process_output" && stored.Record.Stream == stream && stored.Record.Offset == offset {
			if err := os.WriteFile(name, []byte("{}\n"), 0600); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no such chunk")
}
