package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	admissioncontract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/admission"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

func TestTerminalEvidenceSurvivesLaterFollowUp(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	create(t, s, task.Codex)
	complete(t, s)
	s = s.following(t, 2)
	f.receipt.Reference = reference(task.Codex, "turn-2")
	_, err := s.change(ctx, command{"follow-up", "task-1", "next", task.Continue})
	if err != nil {
		t.Fatal(err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if op.Receipt.Result != "final" || op.Receipt.Reference != reference(task.Codex, "turn-1") {
		t.Fatal(op)
	}
}

func TestReconnectQueriesOperationWithoutSubmittingMutation(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish"} {
		t.Run(window, func(t *testing.T) {
			s, j, a, f := setup(task.Codex)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("lost ACK")
			case "finish":
				j.failFinish = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			calls := f.calls
			reconnect := observing(t, j, a, nil)
			r, err := reconnect.Create(ctx, request(task.Codex))
			if err != nil || f.calls != calls {
				t.Fatal(r, err, f.calls)
			}
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if r.Receipt.State != want {
				t.Fatal(r)
			}
		})
	}
}

func TestCancelledCallerCannotDispatchNewEffect(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := s.Create(cancelled, request(task.Codex))
	if !errors.Is(err, context.Canceled) || f.calls != 0 {
		t.Fatal(err, f.calls)
	}
}

func TestAuthorityWithdrawalAfterEffectWithholdsTheReceiptAsUnknown(t *testing.T) {
	for _, c := range windowCases() {
		t.Run(c.name, func(t *testing.T) {
			for _, window := range []string{"dispatch", "finish"} {
				t.Run(window, func(t *testing.T) {
					f := windowSetup(t, c.kind, c.action)
					sends := f.provider.calls
					f.provider.receipt.Lifecycle, f.provider.receipt.Result = task.Completed, "known child result"
					withdraw := func() { f.authority.denied = true }
					if window == "dispatch" {
						f.provider.dispatch = func(func(task.Reference) error) { withdraw() }
					} else {
						f.journal.afterFinish = withdraw
					}
					out, err := f.mutate()
					if err != nil || out == nil || out.Receipt != (task.Receipt{State: task.Uncertain}) || f.provider.calls != sends+1 {
						t.Fatalf("completed effect refused or disclosed: out=%+v err=%v sends=%d", out, err, f.provider.calls)
					}
					requireAbsent(t, f.route, true)
					op, err := f.journal.Lookup(ctx, f.operationID())
					if err != nil || op.Receipt.State != task.Known || op.Receipt.Result != "known child result" {
						t.Fatal("discarded known durable receipt", op, err)
					}
					_, _ = f.mutate()
					if f.provider.calls != sends+1 {
						t.Fatal("disclosure refusal became retry")
					}
				})
			}
		})
	}
}

func TestOwnedAdmissionPublishesOnlyAfterSettledIntentAndClosesOnResult(t *testing.T) {
	for _, provider := range []task.Provider{task.Codex} {
		t.Run(string(provider), func(t *testing.T) {
			_, j, a, f := setup(provider)
			store := &blockedJournal{fakeJournal: j, admit: true, entered: make(chan struct{}), release: make(chan struct{})}
			_, r := ownerRoute(t, store)
			s := ownedService(t, r, a, f)
			requireAbsent(t, r, false)
			// The published contract and service use the same owning route.
			controller, err := admissioncap.New(r, r.Selection())
			if err != nil {
				t.Fatal(err)
			}
			contract := admissioncontract.New(controller)
			f.dispatch = func(func(task.Reference) error) {
				if err := contract.WithCurrent(ctx, func(b *admissioncontract.Binding) error {
					if b == nil || b.TaskID != "task-1" || b.TurnID != "initiating-turn" || b.SessionID != "authority-session" {
						return task.ErrIdentity
					}
					b.TurnID = "mutated-copy"
					return nil
				}); err != nil {
					t.Errorf("published contract: %v", err)
				}
			}
			done := make(chan error, 1)
			go func() { _, err := s.Create(ctx, request(provider)); done <- err }()
			await(t, store.entered)
			// This no-IO inspection must complete while the journal is blocked.
			requireAbsent(t, r, true)
			close(store.release)
			if err := awaitError(t, done); err != nil {
				t.Fatal(err)
			}
			requireActive(t, r)
			before, _ := j.Read(ctx, "task-1")
			if before.Task.Admission.State != task.AdmissionActive || before.Task.Reference.SessionID == before.Task.Admission.Binding.SessionID {
				t.Fatal("admission and provider lineage mixed")
			}
			complete(t, s)
			requireAbsent(t, r, false)
			after, _ := j.Read(ctx, "task-1")
			if after.Task.Admission.State != task.AdmissionClosed || after.Task.DispatchID != "create-1" {
				t.Fatalf("terminal publication: %+v", after)
			}
		})
	}
}

func TestOwnedUnknownWindowsNeverReactivateFromReadOrReplay(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish", "progress"} {
		t.Run(window, func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			_, r := ownerRoute(t, j)
			s := ownedService(t, r, a, f)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("unknown provider outcome")
			case "finish":
				j.failFinish = true
			case "progress":
				j.failProgress = true
				f.progress = []task.Reference{{ThreadID: "thread"}}
				f.ignoreProgressError = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			requireAbsent(t, r, true)
			calls := f.calls
			_, _ = s.Create(ctx, request(task.Codex))
			if f.calls != calls {
				t.Fatal("unknown outcome retried")
			}
			// A replay can close the fence to known absence; it
			// never creates a positive projection, even after an ACK loss.
			if b, _ := current(r); b != nil {
				t.Fatal("replay reactivated admission")
			}
		})
	}
}

func TestRestartDoesNotRestorePersistedPositiveAdmission(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, old := ownerRoute(t, j)
	create(t, ownedService(t, old, a, f), task.Codex)
	_, restarted := ownerRoute(t, j)
	s := ownedService(t, restarted, a, f)
	requireAbsent(t, restarted, false)
	f.observation.Lifecycle, f.observation.Result = task.Running, ""
	_, _ = observed(s)
	create(t, s, task.Codex) // Read receipt, not another provider dispatch.
	requireAbsent(t, restarted, false)
	if f.calls != 1 {
		t.Fatal("restart dispatched provider")
	}
	if _, err := s.change(ctx, command{"steer", "task-1", "steer", task.Message}); err == nil {
		t.Fatal("retained active snapshot admitted steering after restart")
	}
}

func TestFreshFollowupSelectionCannotResurrectOrAffectOldTurn(t *testing.T) {
	for _, provider := range []task.Provider{task.Codex} {
		t.Run(string(provider), func(t *testing.T) {
			_, j, a, f := setup(provider)
			o, old := ownerRoute(t, j)
			s := ownedService(t, old, a, f)
			create(t, s, provider)
			complete(t, s)
			before, _ := j.Read(ctx, "task-1")
			r, err := o.Select(selection(2, "followup-turn"))
			if err != nil {
				t.Fatal(err)
			}
			followup := ownedService(t, r, a, f)
			f.receipt.Reference = reference(provider, "turn-2")
			if _, err := followup.change(ctx, command{"follow-up", "task-1", "follow up", task.Continue}); err != nil {
				t.Fatal(err)
			}
			requireActive(t, r)
			next := before.Task
			next.Lifecycle, next.Admission.State = task.Running, task.AdmissionActive
			if err := old.Observe(ctx, *before, next); err == nil {
				t.Fatal("old observation accepted")
			}
			old.Fence()
			if err := old.Revoke(ctx); err == nil {
				t.Fatal("old route revoked new turn")
			}
			requireActive(t, r)
			persisted, _ := j.Read(ctx, "task-1")
			if persisted.Task.Admission.Binding.TaskEpoch != 2 || persisted.Task.Reference != f.receipt.Reference {
				t.Fatalf("followup identity: %+v", persisted)
			}
		})
	}
}

func TestRevokeInvalidatesBeforeIOAndPreservesProviderEvidence(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	store := &blockedJournal{fakeJournal: j, invalidate: true, revokeEntered: make(chan struct{}), revokeRelease: make(chan struct{})}
	_, r := ownerRoute(t, store)
	s := ownedService(t, r, a, f)
	create(t, s, task.Codex)
	before, _ := j.Read(ctx, "task-1")
	done := make(chan error, 1)
	go func() { done <- r.Revoke(ctx) }()
	await(t, store.revokeEntered)
	requireAbsent(t, r, true) // Gate is free while persistence is blocked.
	close(store.revokeRelease)
	if err := awaitError(t, done); err != nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, false)
	after, _ := j.Read(ctx, "task-1")
	if after.Task.Admission.State != task.AdmissionRevoked || after.Task.Reference != before.Task.Reference || after.Task.Lifecycle != task.Running || after.Pending != before.Pending {
		t.Fatalf("revoke changed provider evidence: %+v", after)
	}
	f.observation.Lifecycle, f.observation.Result = task.Running, ""
	_, _ = observed(s)
	requireAbsent(t, r, false)
	if _, err := s.change(ctx, command{"steer", "task-1", "steer", task.Message}); err == nil {
		t.Fatal("revoked task admitted steering")
	}
}

func TestInFlightCompletionCannotPublishAfterFenceOrOverwriteRevoke(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	store := &blockedJournal{fakeJournal: j, finish: true, entered: make(chan struct{}), release: make(chan struct{}), invalidate: true, revokeEntered: make(chan struct{}), revokeRelease: make(chan struct{})}
	_, r := ownerRoute(t, store)
	s := ownedService(t, r, a, f)
	done := make(chan error, 1)
	go func() { _, err := s.Create(ctx, request(task.Codex)); done <- err }()
	await(t, store.entered)
	r.Fence() // Invalidate the publication token before releasing the writer.
	revoked := make(chan error, 1)
	go func() { revoked <- r.Revoke(ctx) }()
	close(store.release)
	if err := awaitError(t, done); err != nil {
		t.Fatal(err)
	}
	await(t, store.revokeEntered)
	if b, _ := current(r); b != nil {
		t.Fatal("late settled running receipt restored positive admission")
	}
	close(store.revokeRelease)
	if err := awaitError(t, revoked); err != nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, false)
	persisted, _ := j.Read(ctx, "task-1")
	if persisted.Task.Admission.State != task.AdmissionRevoked {
		t.Fatalf("revoke lost: %+v", persisted)
	}
}

func TestPendingCompletionRetainsAlreadyDurableRevoke(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f)
	// Revoke within the sole provider effect, after its launch intention was
	// settled but before the known running receipt reaches Finish.
	f.dispatch = func(func(task.Reference) error) {
		if err := r.Revoke(ctx); err != nil {
			t.Error(err)
		}
	}
	create(t, s, task.Codex)
	requireAbsent(t, r, false)
	snap, _ := j.Read(ctx, "task-1")
	op, _ := j.Lookup(ctx, "create-1")
	if snap.Task.Admission.State != task.AdmissionRevoked || snap.Pending != "" || !op.Settled || op.Receipt.State != task.Known {
		t.Fatalf("late finish: %+v %+v", snap, op)
	}
}

func TestRevokeDuringUnsettledAdmissionPreventsProviderCall(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	store := &blockedJournal{fakeJournal: j, admit: true, entered: make(chan struct{}), release: make(chan struct{})}
	_, r := ownerRoute(t, store)
	s := ownedService(t, r, a, f)
	done := make(chan error, 1)
	go func() { _, err := s.Create(ctx, request(task.Codex)); done <- err }()
	await(t, store.entered)
	r.Fence()
	close(store.release)
	// The intent is stored and the route says that nothing is sent over it.
	if err := awaitError(t, done); err != nil {
		t.Fatalf("unsettled launch: %v", err)
	}
	if op, _ := j.Lookup(ctx, "create-1"); op == nil || !op.Settled || op.Receipt != (task.Receipt{State: task.Rejected, Code: task.NotSent}) {
		t.Fatal("fenced launch was not settled as not sent", op)
	}
	if f.calls != 0 {
		t.Fatal("fenced launch called provider")
	}
	if b, _ := current(r); b != nil {
		t.Fatal("stale admission completion restored positive")
	}
	if err := r.Revoke(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAuthorityDenialAndLostRevokeACKRemainFenced(t *testing.T) {
	for _, window := range []string{"authority", "revoke"} {
		t.Run(window, func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			_, r := ownerRoute(t, j)
			s := ownedService(t, r, a, f)
			create(t, s, task.Codex)
			if window == "authority" {
				a.denied = true
				if _, err := s.Create(ctx, request(task.Codex)); err == nil {
					t.Fatal("authority denial ignored")
				}
			} else {
				j.failFinish = true
				if err := r.Revoke(ctx); err == nil {
					t.Fatal("lost revoke ACK ignored")
				}
			}
			requireAbsent(t, r, true)
			_, _ = r.Read(ctx, "task-1")
			_, _ = r.Lookup(ctx, "create-1")
			requireAbsent(t, r, true)
		})
	}
}

func TestPrelaunchRevokeAndUnownedConstructorCannotIssueAdmission(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, r := ownerRoute(t, j)
	if err := r.Revoke(ctx); !errors.Is(err, task.ErrNotFound) {
		t.Fatal(err)
	}
	_, _ = ownedService(t, r, a, f).Create(ctx, request(task.Codex))
	if f.calls != 0 {
		t.Fatal("closed prelaunch epoch reused")
	}
	requireAbsent(t, r, true)
	_, other := ownerRoute(t, journal())
	s, err := build(other, a, f, false)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.Create(ctx, request(task.Codex))
	if f.calls != 0 {
		t.Fatal("unowned service used owning journal")
	}
	requireAbsent(t, other, false)
}

func TestLegacyIntentFingerprintRemainsCompatible(t *testing.T) {
	i := task.Intent{OperationID: "create-1", TaskID: "task-1", Action: task.Create, Binding: binding(task.Codex)}
	// This is the previously published persistent intention schema. Admission
	// must be absent for old preparation entries, including field order.
	legacy := struct {
		OperationID, TaskID, Digest string
		Action                      task.Action
		Binding                     task.Binding
		Parent                      task.Parent
		Expected                    task.Reference
	}{i.OperationID, i.TaskID, i.Digest, i.Action, i.Binding, i.Parent, i.Expected}
	want, _ := json.Marshal(struct {
		Intent  any
		Message string
	}{legacy, "bounded task"})
	s, _, _, _ := setup(task.Codex)
	if got := s.fingerprint(i, "bounded task", ""); got != sum(want) {
		t.Fatalf("legacy intention fingerprint changed: %s", got)
	}
	i.Admission = task.AdmissionBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task-1", TaskEpoch: 1, ParticipantID: "coding-participant", TurnID: "initiating-turn"}
	if s.fingerprint(i, "bounded task", "") == sum(want) {
		t.Fatal("owned intention omitted admission identity")
	}
}

func ExampleCapability_Build() {
	// Concrete composition using a memory fixture, not production IO evidence.
	j := journal()
	o, _ := taskrepo.New(j, "task-1")
	r, _ := o.Select(selection(1, "initiating-turn"))
	a := &fakeAuthority{binding: binding(task.Codex)}
	f := &fakeProvider{caps: task.Capabilities{Create: true}, receipt: task.Receipt{State: task.Known, Reference: reference(task.Codex, "turn-1"), Lifecycle: task.Running}, observation: client.Observation{Reference: reference(task.Codex, "turn-1"), Lifecycle: task.Completed, Result: "final"}}
	s, _ := build(r, a, f, true)
	controller, _ := admissioncap.New(r, r.Selection())
	contract := admissioncontract.New(controller)
	show := func() {
		_ = contract.WithCurrent(ctx, func(b *admissioncontract.Binding) error { fmt.Println(b != nil); return nil })
	}
	show()
	_, _ = s.Create(ctx, request(task.Codex))
	show()
	_, _ = observed(s)
	show()
	// Output:
	// false
	// true
	// false
}

// WithCurrent must not call the backing journal, even when an active value is
// required. Reads here are deliberately unavailable after launch publication.
type inspectionJournal struct {
	*fakeJournal
	forbidReads bool
}

func (j *inspectionJournal) Read(c context.Context, id string) (*repo.Snapshot, error) {
	if j.forbidReads {
		return nil, task.ErrUnavailable
	}
	return j.fakeJournal.Read(c, id)
}

func (j *inspectionJournal) Lookup(c context.Context, id string) (*repo.Operation, error) {
	if j.forbidReads {
		return nil, task.ErrUnavailable
	}
	return j.fakeJournal.Lookup(c, id)
}

func TestCurrentInspectionDoesNotUseJournalAndSerializesRevoke(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	store := &inspectionJournal{fakeJournal: j}
	_, r := ownerRoute(t, store)
	create(t, ownedService(t, r, a, f), task.Codex)
	store.forbidReads = true
	requireActive(t, r)
	store.forbidReads = false
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- r.WithCurrent(ctx, func(b *task.CurrentBinding) error {
			if b == nil {
				return task.ErrState
			}
			close(entered)
			<-release
			if *b != r.Selection() {
				return task.ErrIdentity
			}
			return nil
		})
	}()
	await(t, entered)
	revoked := make(chan error, 1)
	go func() { revoked <- r.Revoke(ctx) }()
	// Revoke may wait only on this no-IO callback before persistence. Once the
	// callback returns, the caller can perform a separate Computer update.
	close(release)
	if err := awaitError(t, done); err != nil {
		t.Fatal(err)
	}
	if err := awaitError(t, revoked); err != nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, false)
}

func TestLostTerminalPublicationClosesCurrentAdmission(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f)
	create(t, s, task.Codex)
	j.failObserve = true
	if _, err := observed(s); err == nil {
		t.Fatal(err)
	}
	requireAbsent(t, r, true)
	if f.calls != 1 {
		t.Fatal("observation dispatched a second task")
	}
}

type corruptAdmissionJournal struct {
	*fakeJournal
	change func(*repo.Admission)
}

func (j *corruptAdmissionJournal) Admit(c context.Context, i task.Intent, v uint64, next task.Task) (*repo.Admission, error) {
	out, err := j.fakeJournal.Admit(c, i, v, next)
	if err == nil {
		j.change(out)
	}
	return out, err
}

func TestMalformedPersistenceAcknowledgementCannotAdmitProviderEffect(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*repo.Admission)
	}{
		{"task", func(a *repo.Admission) { a.Snapshot.Task.ID = "different-task" }},
		{"binding", func(a *repo.Admission) { a.Snapshot.Task.Binding.Model = "different-model" }},
		{"pending", func(a *repo.Admission) { a.Snapshot.Pending = "" }},
		{"revision", func(a *repo.Admission) { a.Snapshot.Revision = 0 }},
		{"settled", func(a *repo.Admission) { a.Operation.Settled = true }},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			_, r := ownerRoute(t, &corruptAdmissionJournal{j, test.change})
			_, err := ownedService(t, r, a, f).Create(ctx, request(task.Codex))
			if !errors.Is(err, task.ErrUnknown) || f.calls != 0 {
				t.Fatalf("malformed admission: %v calls=%d", err, f.calls)
			}
			requireAbsent(t, r, true)
		})
	}
}

func TestRejectedProgressClosesAdmissionBeforeProviderReturns(t *testing.T) {
	_, j, a, f := setup(task.Codex)
	_, r := ownerRoute(t, j)
	s := ownedService(t, r, a, f)
	f.dispatch = func(progress func(task.Reference) error) {
		// The provider ignores a contradictory lineage callback. Its later known
		// receipt cannot keep native admission open in the intervening window.
		if err := progress(task.Reference{SessionID: "foreign-session"}); !errors.Is(err, task.ErrIdentity) {
			t.Error(err)
		}
		requireAbsent(t, r, true)
	}
	result, err := s.Create(ctx, request(task.Codex))
	if err != nil || result.Receipt.State != task.Uncertain {
		t.Fatalf("invalid progress: %+v %v", result, err)
	}
	requireAbsent(t, r, true)
	op, _ := j.Lookup(ctx, "create-1")
	if op.Settled || op.Lineage != (task.Reference{}) {
		t.Fatalf("contradiction settled: %+v", op)
	}
}

// refusingJournal answers every admission with one error and stores nothing.
type refusingJournal struct {
	*fakeJournal
	err error
}

func (j refusingJournal) Admit(context.Context, task.Intent, uint64, task.Task) (*repo.Admission, error) {
	return nil, j.err
}

// Only a journal without room says that nothing was stored. One that went away
// may hold the operation.
func TestAFullJournalIsUnavailableAndALostOneUnknown(t *testing.T) {
	for _, c := range []struct{ met, want error }{
		{task.ErrFull, task.ErrUnavailable},
		{task.ErrUnavailable, task.ErrUnknown},
		{task.ErrUnknown, task.ErrUnknown},
		{errors.New("lost admit acknowledgement"), task.ErrUnknown},
	} {
		_, j, a, f := setup(task.Codex)
		s := newService(refusingJournal{j, c.met}, a, f)
		if out, err := s.Create(ctx, request(task.Codex)); out != nil || err != c.want || f.calls != 0 {
			t.Fatal(c.met, out, err, f.calls)
		}
	}
}

func TestLostAcknowledgementsNeverDispatchAgain(t *testing.T) {
	for _, window := range []string{"admit", "dispatch", "finish"} {
		t.Run(window, func(t *testing.T) {
			s, j, a, f := setup(task.Codex)
			switch window {
			case "admit":
				j.failAdmit = true
			case "dispatch":
				f.dispatchErr = errors.New("lost provider acknowledgement")
			case "finish":
				j.failFinish = true
			}
			_, _ = s.Create(ctx, request(task.Codex))
			calls := f.calls
			reconnect := newService(j, a, f)
			r, err := reconnect.Create(ctx, request(task.Codex))
			if err != nil {
				t.Fatal(err)
			}
			want := task.Uncertain
			if window == "finish" {
				want = task.Known
			}
			if r.Receipt.State != want || f.calls != calls {
				t.Fatalf("replay %+v calls=%d", r, f.calls)
			}
			req := request(task.Codex)
			req.OperationID = "different-key"
			_, _ = reconnect.Create(ctx, req)
			if f.calls != calls {
				t.Fatal("fresh key duplicated task")
			}
		})
	}
}

func TestProgressSurvivesLostProviderAck(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "thread"}, reference(task.Codex, "turn-1")}
	f.dispatchErr = errors.New("lost terminal acknowledgement")
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
	if j.lineage["create-1"] != reference(task.Codex, "turn-1") {
		t.Fatal(j.lineage)
	}
	createReq := request(task.Codex)
	_, _ = s.Create(ctx, createReq)
	if f.calls != 1 {
		t.Fatal(f.calls)
	}
}

func TestFailedProgressCannotBeIgnoredByProvider(t *testing.T) {
	s, _, _, f := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "foreign"}, reference(task.Codex, "turn-1")}
	f.ignoreProgressError = true
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatal(r, err)
	}
}

func TestRejectionAfterLineageCannotReleaseFence(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	f.progress = []task.Reference{{ThreadID: "thread"}}
	f.receipt = task.Receipt{State: task.Rejected, Code: "TASK_PROVIDER_REFUSED"}
	r, err := s.Create(ctx, request(task.Codex))
	if err != nil || r.Receipt.State != task.Uncertain {
		t.Fatalf("contradictory receipt: %+v %v", r, err)
	}
	snapshot, _ := j.Read(ctx, "task-1")
	if snapshot.Pending != "create-1" || j.lineage["create-1"].ThreadID != "thread" {
		t.Fatal("lost uncertain lineage", snapshot)
	}
	query, err := j.Lookup(ctx, "create-1")
	if err != nil || query.Lineage.ThreadID != "thread" || query.Receipt.State != task.Uncertain {
		t.Fatal("lost query lineage", query, err)
	}
	_, _ = s.Create(ctx, request(task.Codex))
	if f.calls != 1 {
		t.Fatal("replayed uncertain effect")
	}
}

// The one refusal that a thread does not contradict.
func TestACreateThatWasNotSentIsRefusedWithItsThread(t *testing.T) {
	refused := task.Receipt{State: task.Rejected, Code: task.NotSent}
	for at, settled := range map[task.Reference]bool{{ThreadID: "thread"}: true, {ThreadID: "thread", TurnID: "turn"}: false} {
		s, j, _, f := setup(task.Codex)
		f.progress, f.receipt = []task.Reference{at}, refused
		r, err := s.Create(ctx, request(task.Codex))
		if err != nil || (r.Receipt == refused) != settled || !settled && r.Receipt.State != task.Uncertain {
			t.Fatal(at, r, err)
		}
		snapshot, _ := j.Read(ctx, "task-1")
		if (snapshot.Pending == "") != settled || (snapshot.Task.Lifecycle == task.Refused) != settled {
			t.Fatal(at, snapshot)
		}
	}
}

func TestConcurrentProviderCallbacksUseOwningInfraGate(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	f.dispatch = func(progress func(task.Reference) error) {
		var jobs sync.WaitGroup
		for range 32 {
			jobs.Go(func() {
				if err := progress(reference(task.Codex, "turn-1")); err != nil {
					t.Errorf("progress: %v", err)
				}
			})
		}
		jobs.Wait()
	}
	create(t, s, task.Codex)
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Lineage != reference(task.Codex, "turn-1") {
		t.Fatalf("lineage: %+v", op)
	}
}

func TestProgressPublicationLossCannotBeSettledByProviderReceipt(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	j.failProgress = true
	f.progress = []task.Reference{reference(task.Codex, "turn-1")}
	f.ignoreProgressError = true
	out, err := s.Create(ctx, request(task.Codex))
	if err != nil || out.Receipt.State != task.Uncertain {
		t.Fatalf("create: %+v %v", out, err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	snapshot, _ := j.Read(ctx, "task-1")
	if op.Settled || op.Lineage != reference(task.Codex, "turn-1") || snapshot.Pending != "create-1" {
		t.Fatalf("lost progress fence: %+v %+v", op, snapshot)
	}
	replay, err := s.Create(ctx, request(task.Codex))
	if err != nil || replay.Receipt.State != task.Uncertain || f.calls != 1 {
		t.Fatalf("replay: %+v %v calls=%d", replay, err, f.calls)
	}
}

func TestCompletedDispatchRejectsLateProgress(t *testing.T) {
	s, j, _, f := setup(task.Codex)
	var late func(task.Reference) error
	f.dispatch = func(progress func(task.Reference) error) { late = progress }
	create(t, s, task.Codex)
	if err := late(task.Reference{ThreadID: "foreign"}); !errors.Is(err, task.ErrUnknown) {
		t.Fatalf("late callback: %v", err)
	}
	op, _ := j.Lookup(ctx, "create-1")
	if !op.Settled || op.Lineage != (task.Reference{}) {
		t.Fatalf("late progress mutated journal: %+v", op)
	}
}

func TestAnExactTargetIsNeitherSuppliedNorChangedOnReplay(t *testing.T) {
	at := reference(task.Codex, "turn-1")
	published := task.Intent{ExactDispatchID: "create-1", Expected: at}
	if !exactTargetMatches(published, "create-1", &at) || exactTargetMatches(published, "", nil) || !exactTargetMatches(task.Intent{}, "create-1", nil) {
		t.Fatal("exact target of a replay")
	}
	other := reference(task.Codex, "turn-2")
	if exactTargetMatches(published, "create-1", &other) || exactTargetMatches(published, "other", &at) {
		t.Fatal("changed exact target accepted")
	}
}

// The digests are those that the engine stored before the turn became a
// capability: a journal of then must still be answered.
func TestAStoredDigestOfBeforeStillReplays(t *testing.T) {
	first := task.AdmissionBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task-1", TaskEpoch: 1, ParticipantID: "coding-participant", TurnID: "initiating-turn"}
	second := first
	second.TaskEpoch, second.TurnID = 2, "followup-turn"
	at := reference(task.Codex, "turn-1")
	for _, c := range []struct {
		effect capability.HandoffEffect
		intent task.Intent
	}{
		{capability.HandoffEffect{Action: task.Create, OperationID: "create-1", Message: "bounded task", Selection: request(task.Codex).Selection},
			task.Intent{Admission: first, Digest: "f68a70316f797e101276c66567f37ca668227c13df87b4adcee2adb60ebe51ad"}},
		{capability.HandoffEffect{Action: task.Continue, OperationID: "next-1", Message: "go on", DispatchID: "create-1"},
			task.Intent{Admission: second, Expected: at, Digest: "8f0f8e01d3f52b8d0da3f23266ff2a4ad302f34f93fcfe57fa56cb83b0e6f07f"}},
		{capability.HandoffEffect{Action: task.Message, OperationID: "next-1", Message: "go on", DispatchID: "create-1"},
			task.Intent{Admission: first, Expected: at, Digest: "3e683e52b489ba3883183d80ac5c8bafe44d90ab49724c514021912627065a2d"}},
		{capability.HandoffEffect{Action: task.Cancel, OperationID: "next-1", DispatchID: "create-1", Expected: at},
			task.Intent{Admission: first, Expected: at, ExactDispatchID: "create-1", Digest: "df47018449f489f48a40ee947dbb3a509c36e81d1cdb26045065e5969be8044a"}},
	} {
		t.Run(string(c.effect.Action), func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			c.effect.TaskID = "task-1"
			c.intent.OperationID, c.intent.TaskID, c.intent.Action, c.intent.Binding = c.effect.OperationID, "task-1", c.effect.Action, a.binding
			want := task.Receipt{State: task.Known, Reference: at, Lifecycle: task.Running}
			j.ops[c.effect.OperationID] = repo.Operation{Intent: c.intent, Receipt: want, Settled: true}
			// A stored operation is read over the route of its own admission.
			at := c.intent.Admission
			owner, err := taskrepo.New(j, "task-1")
			if err != nil {
				t.Fatal(err)
			}
			route, err := owner.Select(task.CurrentBinding{OwnerID: at.OwnerID, SessionID: at.SessionID, TaskID: at.TaskID, TaskEpoch: at.TaskEpoch, ParticipantID: at.ParticipantID, TurnID: at.TurnID})
			if err != nil {
				t.Fatal(err)
			}
			for _, effects := range []bool{false, true} {
				s, err := build(route, a, f, effects)
				if err != nil {
					t.Fatal(err)
				}
				if receipt, err := s.Apply(ctx, c.effect); err != nil || receipt != want {
					t.Fatal(receipt, err)
				}
			}
			if f.calls != 0 {
				t.Fatal("a replay was sent", f.calls)
			}
		})
	}
}

func TestAStoredOperationOfAChatParentAnswersConflict(t *testing.T) {
	for _, action := range []task.Action{task.Create, task.Message} {
		t.Run(string(action), func(t *testing.T) {
			_, j, a, f := setup(task.Codex)
			s := newService(j, a, f)
			e := capability.HandoffEffect{Action: action, OperationID: "old", TaskID: "task-1", Message: "text", DispatchID: "create-1", Selection: request(task.Codex).Selection}
			intent := task.Intent{OperationID: "old", TaskID: "task-1", Action: action, Binding: a.binding, Parent: task.Parent{ThreadID: "parent", TurnID: "parent-turn"},
				Admission: task.AdmissionBinding{OwnerID: "owner", SessionID: "authority-session", TaskID: "task-1", TaskEpoch: 1, ParticipantID: "coding-participant", TurnID: "initiating-turn"}}
			intent.Digest = s.fingerprint(intent, "text", map[task.Action]string{task.Message: "create-1"}[action])
			j.ops["old"] = repo.Operation{Intent: intent, Settled: true, Receipt: task.Receipt{State: task.Known}}
			if receipt, err := s.Apply(ctx, e); err != task.ErrConflict || receipt != (task.Receipt{}) {
				t.Fatal(receipt, err)
			}
		})
	}
}

// What an effect is told when something refuses it after its intent is stored.
func TestTheFourAnswersOfARefusalAfterAdmission(t *testing.T) {
	refused := task.Receipt{State: task.Rejected, Code: "TASK_AUTHORITY_REFUSED"}
	unsent := task.Receipt{State: task.Rejected, Code: task.NotSent}
	unknown := task.Receipt{State: task.Uncertain}
	for name, c := range map[string]struct {
		arm     func(*windowFixture)
		want    task.Receipt
		stored  task.ReceiptState
		settled bool
		sends   int
		// fenced says that no later write closed the fence to a known absence.
		fenced bool
	}{
		"authority": {func(f *windowFixture) { f.journal.afterAdmit = func() { f.authority.denied = true } }, refused, task.Rejected, true, 0, false},
		"not sent":  {func(f *windowFixture) { f.journal.afterAdmit = f.route.Fence }, unsent, task.Rejected, true, 0, false},
		"unknown": {func(f *windowFixture) {
			f.journal.afterAdmit = func() { f.route.Fence(); f.journal.failFinish = true }
		}, unknown, task.Rejected, true, 0, true},
		"withheld": {func(f *windowFixture) { f.journal.afterFinish = func() { f.authority.denied = true } }, unknown, task.Known, true, 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := windowSetup(t, task.Codex, task.Create)
			c.arm(f)
			out, err := f.mutate()
			if err != nil || out.Receipt != c.want || f.provider.calls != c.sends {
				t.Fatal(out, err, f.provider.calls)
			}
			op, _ := f.journal.Lookup(ctx, "create-1")
			if op.Settled != c.settled || op.Receipt.State != c.stored {
				t.Fatal(op)
			}
			requireAbsent(t, f.route, c.fenced)
		})
	}
}
