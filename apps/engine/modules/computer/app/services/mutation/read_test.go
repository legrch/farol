package mutation

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestMutationReadMissingAndPreparedNeverAdmit(t *testing.T) {
	f := newExecutionFixture(t)
	_, err := f.service.Read(context.Background(), ReadQuery(f.request))
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_NOT_FOUND")
	prepared, err := mutation.NewPrepared(bindingFor(f.request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	out, err := f.service.Read(context.Background(), ReadQuery(f.request))
	if err != nil || out.Phase != "outcome_unknown" || f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatalf("%#v %v", out, err)
	}
}
func TestMutationReadRetainedResultUnderNewSelectedTurn(t *testing.T) {
	f := newExecutionFixture(t)
	_, err := f.service.Execute(context.Background(), ExecuteCommand(f.request))
	if err != nil {
		t.Fatal(err)
	}
	f.lease.binding.TurnID = "new-turn"
	f.request.TurnID = "new-turn"
	f.request.CallID = "read-call"
	f.request.Generation = 100
	reader, err := NewForExecution("op", f.lease, f.store, f.native, testDigest{}, &sync.Mutex{}, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	out, err := reader.Read(context.Background(), ReadQuery(f.request))
	if err != nil || out.Phase != "completed" || out.TurnID != "new-turn" || out.Generation != 100 || f.native.calls != 1 || f.store.admissions != 1 || f.store.saves != 1 {
		t.Fatalf("%#v %v", out, err)
	}
	f.lease.a.Generation++
	out, err = reader.Read(context.Background(), ReadQuery(f.request))
	if err == nil || out != nil {
		t.Fatal("disclosed after generation change")
	}
}

func TestMutationReadPreparedPeerCanLaterObserveTerminal(t *testing.T) {
	f := newExecutionFixture(t)
	prepared, err := mutation.NewPrepared(bindingFor(f.request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = prepared
	out, err := f.service.Execute(context.Background(), ExecuteCommand(f.request))
	if err != nil || out.Phase != "outcome_unknown" {
		t.Fatalf("%#v %v", out, err)
	}
	terminal, err := prepared.Complete(mutation.Receipt{Operation: mutation.WriteKind, RelativePath: "note.md", Bytes: 3, AfterSHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulated first owner completion, not a retry/tombstone by this observer.
	f.store.record = terminal
	read, err := f.service.Read(context.Background(), ReadQuery(f.request))
	if err != nil || read.Phase != "completed" || f.native.calls != 0 || f.store.saves != 0 || f.store.admissions != 1 {
		t.Fatalf("%#v %v", read, err)
	}
}

func TestMutationReadInvalidStoredStateIsUnavailable(t *testing.T) {
	f := newExecutionFixture(t)
	f.store.record = &mutation.State{}
	_, err := f.service.Read(context.Background(), ReadQuery(f.request))
	requireCode(t, err, "COMPUTER_MUTATION_STORE_UNAVAILABLE")
	if f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatal("invalid state caused effect")
	}
}

// unreadableStore is a journal whose reads fail after whatever Admit did.
type unreadableStore struct{ *testStore }

func (s unreadableStore) Load(context.Context, mutation.Identity) (*mutation.State, error) {
	return nil, errors.New("unreadable journal")
}

// A lost admission acknowledgement may have left the operation admitted. What
// the journal shows afterwards, nothing or an error, cannot settle that, so a
// read keeps answering what the attempt retained.
func TestMutationReadKeepsALostAdmissionUnknown(t *testing.T) {
	for _, mode := range []string{"empty", "unreadable"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecutionFixture(t)
			if mode == "unreadable" {
				f.service.repository = unreadableStore{f.store}
			}
			f.store.admitErr = errors.New("lost admission acknowledgement")
			_, err := f.service.Execute(context.Background(), ExecuteCommand(f.request))
			requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			for range 2 {
				out, err := f.service.Read(context.Background(), ReadQuery(f.request))
				if out != nil {
					t.Fatalf("lost admission disclosed %#v", out)
				}
				requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
			}
			if f.store.admissions != 1 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("observing a lost admission caused an effect")
			}
			other := f.request
			other.Operation = Write{RelativePath: "note.md", Content: "different"}
			_, err = f.service.Read(context.Background(), ReadQuery(other))
			requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
		})
	}
}

// A retained refusal is returned as it was: it is neither forgotten when the
// journal looks empty nor upgraded to an unknown outcome.
func TestMutationReadKeepsARefusedAdmission(t *testing.T) {
	f := newExecutionFixture(t)
	foreign, err := mutation.NewPrepared(bindingFor(f.request, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
	if err != nil {
		t.Fatal(err)
	}
	f.store.record = foreign
	_, err = f.service.Execute(context.Background(), ExecuteCommand(f.request))
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	f.store.record = nil
	_, err = f.service.Read(context.Background(), ReadQuery(f.request))
	requireCode(t, err, "COMPUTER_MUTATION_OPERATION_CONFLICT")
	if f.store.admissions != 1 || f.store.saves != 0 || f.native.calls != 0 {
		t.Fatal("observing a refusal caused an effect")
	}
}

// A settled record of this exact request is the fact itself, so a refusal or a
// loss retained from a later attempt does not hide it.
func TestMutationReadShowsASettledRecordBesideABlockedAttempt(t *testing.T) {
	for _, mode := range []string{"cancelled", "lost admission"} {
		t.Run(mode, func(t *testing.T) {
			f := newExecutionFixture(t)
			prepared, err := mutation.NewPrepared(bindingFor(f.request, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
			if err != nil {
				t.Fatal(err)
			}
			blocked := unknown("operation-store")
			if mode == "cancelled" {
				blocked = errors.New("refused before admission")
			}
			binding := prepared.Binding()
			f.service.binding, f.service.blocked = &binding, blocked
			f.store.record = prepared
			if out, err := f.service.Read(context.Background(), ReadQuery(f.request)); out != nil || err != blocked {
				t.Fatal("an unsettled record replaced the retained answer", out, err)
			}
			f.store.record, err = prepared.Complete(mutation.Receipt{Operation: mutation.WriteKind, RelativePath: "note.md", Bytes: 3, AfterSHA256: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"})
			if err != nil {
				t.Fatal(err)
			}
			out, err := f.service.Read(context.Background(), ReadQuery(f.request))
			if err != nil || out.Phase != "completed" || out.Publication != "durable" {
				t.Fatalf("%#v %v", out, err)
			}
			if f.store.admissions != 0 || f.store.saves != 0 || f.native.calls != 0 {
				t.Fatal("observation caused an effect")
			}
		})
	}
}

// overtakenStore runs an attempt while a read waits for the journal, then
// answers with what the journal showed before it.
type overtakenStore struct {
	*testStore
	attempt func()
	fail    error
}

func (s *overtakenStore) Load(context.Context, mutation.Identity) (*mutation.State, error) {
	if attempt := s.attempt; attempt != nil {
		s.attempt = nil
		attempt()
	}
	return nil, s.fail
}

func TestMutationReadPrefersAnAttemptThatFinishedDuringTheJournalRead(t *testing.T) {
	for _, fail := range []error{nil, errors.New("fenced journal")} {
		f := newExecutionFixture(t)
		f.store.admitErr = errors.New("lost admission acknowledgement")
		f.service.repository = &overtakenStore{testStore: f.store, fail: fail, attempt: func() {
			_, _ = f.service.Execute(context.Background(), ExecuteCommand(f.request))
		}}
		_, err := f.service.Read(context.Background(), ReadQuery(f.request))
		requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")

		f = newExecutionFixture(t)
		f.service.repository = &overtakenStore{testStore: f.store, fail: fail, attempt: func() {
			_, _ = f.service.Execute(context.Background(), ExecuteCommand(f.request))
		}}
		out, err := f.service.Read(context.Background(), ReadQuery(f.request))
		if err != nil || out.Phase != "completed" || f.native.calls != 1 {
			t.Fatalf("%#v %v", out, err)
		}

		f = newExecutionFixture(t)
		f.service.repository = &overtakenStore{testStore: f.store, fail: fail, attempt: func() { f.service.pending = true }}
		_, err = f.service.Read(context.Background(), ReadQuery(f.request))
		requireCode(t, err, "COMPUTER_MUTATION_IN_PROGRESS")
	}
}
