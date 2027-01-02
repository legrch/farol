package mutation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// mutationLedger is one root's operation ledger for mutation attempts.
type mutationLedger struct {
	gate    sync.Mutex
	state   ledger.State
	records map[string]*mutationRecord
	claims  []string
	claim   error
}

type mutationRecord struct {
	attempt *writecap.Attempt
	pending bool
	settled bool
	failure error
	rested  bool
}

func (l *mutationLedger) AdmitOperation(_ context.Context, a repoport.LedgerAdmission[*writecap.Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.WithGate(func(held repoport.LedgerHeld[*writecap.Attempt]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &mutationRecord{
				attempt: a.Attempt,
				pending: true,
			}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	l.claims = append(l.claims, a.OperationID)
	return refusal, l.claim
}

func (l *mutationLedger) WithGate(fn func(repoport.LedgerHeld[*writecap.Attempt])) {
	l.gate.Lock()
	defer l.gate.Unlock()
	fn(mutationHeld{l})
}

type mutationHeld struct {
	l *mutationLedger
}

func (h mutationHeld) Attempt(id string) *repoport.AttemptResult[*writecap.Attempt] {
	r := h.l.records[id]
	if r == nil {
		return nil
	}
	return &repoport.AttemptResult[*writecap.Attempt]{Value: r.attempt}
}

func (h mutationHeld) Entry(id string) ledger.Entry {
	r := h.l.records[id]
	if r == nil {
		return ledger.Entry{Missing: true}
	}
	owner := identity.ChatGPT
	if r.attempt != nil {
		owner = r.attempt.Client()
	}
	return ledger.Entry{
		Client:  owner,
		Phase:   ledger.PhaseOf(r.pending, r.settled),
		Earlier: r.rested || r.attempt.Earlier(),
		Rested:  r.rested,
	}
}

func (h mutationHeld) Failure(id string) error {
	return h.l.records[id].failure
}

func (h mutationHeld) Finish(p repoport.LedgerFinishParams) {
	r := h.l.records[p.ID]
	r.failure, r.pending, r.settled = p.Outcome.Failure, false, p.Outcome.Settled
}

func (h mutationHeld) Fail(p repoport.FailParams) {
	h.l.records[p.ID].failure = p.Err
}

func (h mutationHeld) Settle(p repoport.SettleParams) {
	h.l.records[p.ID].settled = p.Settled
}

func (h mutationHeld) State() *ledger.State {
	return &h.l.state
}

func (h mutationHeld) Len() int {
	return len(h.l.records)
}

func (h mutationHeld) Entries() ledger.Entries {
	return func(func(ledger.Entry) bool) {}
}

func (h mutationHeld) Attempts() func(func(string, *writecap.Attempt) bool) {
	return func(func(string, *writecap.Attempt) bool) {}
}

// mutationSlot is one live slot whose route admits the fixture's lease.
type mutationSlot struct {
	caller identity.Client
	lease  capabilityport.Execution
	ready  bool
	denied error
}

func (*mutationSlot) Background(capabilityport.Execution) capabilityport.Execution { return nil }

func (s *mutationSlot) Host() connector.Host {
	return connector.Host{
		Client:              s.caller,
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		BuildID:             "build",
		RuntimeID:           "runtime",
		ConnectorGeneration: 2,
	}
}

func (s *mutationSlot) Publication() identity.Publication {
	return identity.Publication{Generation: "7"}
}

func (s *mutationSlot) Execution() identity.Execution {
	return identity.Execution{Generation: "90"}
}

func (s *mutationSlot) Binding() identity.Binding {
	return identity.Binding{}
}

func (s *mutationSlot) Commands() authority.Commands { return authority.NoCommands }

func (s *mutationSlot) Sealed() authority.Approval {
	return authority.Approval{}
}

func (s *mutationSlot) Routed() bool { return s.ready }

func (s *mutationSlot) Ready() bool { return s.ready }

func (s *mutationSlot) Current(_ context.Context, inspect func(bool) error) error {
	return inspect(true)
}

func (s *mutationSlot) Admit(context.Context, authority.Capability) (capabilityport.Execution, error) {
	if s.denied != nil {
		return nil, s.denied
	}
	return s.lease, nil
}

type mutationHarness struct {
	f    executionFixture
	l    *mutationLedger
	d    Deps
	c    *Service
	slot *mutationSlot
}

func newMutationHarness(t *testing.T) *mutationHarness {
	t.Helper()
	f := newExecutionFixture(t)
	l := &mutationLedger{records: map[string]*mutationRecord{}}
	d := Deps{
		Writes:   writes(l),
		Identity: identityOf("owner"),
		Engine:   engineOf(f.engine(testDigest{})),
		Digester: digesterOf(testDigest{}),
		Clock:    currentClockStub(func() clock.Clock { return f.clock }),
	}
	return &mutationHarness{
		f: f,
		l: l,
		d: d,
		c: New(d),
		slot: &mutationSlot{
			caller: identity.ChatGPT,
			lease:  f.lease,
			ready:  true,
		},
	}
}

func identityOf(owner string) identityStub {
	return func() clientport.ConnectorIdentity {
		return clientport.ConnectorIdentity{
			OwnerID:    owner,
			ComputerID: "computer",
			ProfileID:  "profile",
		}
	}
}

func engineOf(engine capabilityport.MutationEngine) engineStub {
	return func() capabilityport.MutationEngine { return engine }
}

func digesterOf(digester clientport.MutationDigester) digestStub {
	return func() clientport.MutationDigester { return digester }
}

func (h *mutationHarness) command(id string) MutateWorkspaceCommand {
	return MutateWorkspaceCommand{
		OperationID: id,
		CallID:      "call",
		Request: ConnectorCommand{
			WorkspaceID: "work",
			Operation: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		},
	}
}

func boundaryCode(t *testing.T, err error, code string) {
	t.Helper()
	var marked *domain.MutationBoundary
	if !errors.As(err, &marked) {
		t.Fatalf("not a boundary error: %v", err)
	}
	requireCode(t, marked.Err, code)
}

func TestUnsettledAndBoundaryUnwrap(t *testing.T) {
	cause := errors.New("cause")
	if !errors.Is(&Unsettled{Cause: &domain.MutationBoundary{Err: cause}}, cause) || (&domain.MutationBoundary{}).Error() == "" || (&Unsettled{}).Error() != "connector_mutation_unsettled" {
		t.Fatal("markers")
	}
	if settled(&mutation.ConnectorOutcome{Outcome: mutation.Outcome{
		Publication: "durable",
		Phase:       "completed",
	}}, nil) != true || settled(&mutation.ConnectorOutcome{Outcome: mutation.Outcome{
		Publication: "memory",
		Phase:       "completed",
	}}, nil) {
		t.Fatal("settlement")
	}
}

func TestMutateRunsOnceAndKeepsItsEngine(t *testing.T) {
	h := newMutationHarness(t)
	out, err := For(h.c, h.slot).MutateWorkspace(context.Background(), h.command("op"))
	if err != nil || out.Response == nil || out.Response.OperationID != "op" || len(h.l.claims) != 1 {
		t.Fatal("mutation", out, err)
	}
	r := h.l.records["op"]
	if r.pending || r.attempt.Unran() || r.attempt.Workspace() != "work" || r.attempt.Path() != "note.md" || r.attempt.Generation() != 7 || r.settled != settled(out.Response, nil) {
		t.Fatal("finished attempt lost its engine or target")
	}
	if _, err := For(h.c, h.slot).MutateWorkspace(context.Background(), h.command("op")); len(h.l.claims) != 1 {
		t.Fatal("a consumed operation was admitted again", err)
	} else {
		boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	}
}

func TestMutateRefusalsBeforeTheEngine(t *testing.T) {
	ctx := context.Background()
	h := newMutationHarness(t)
	bad := h.command("bad id")
	_, err := For(h.c, h.slot).MutateWorkspace(ctx, bad)
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
	h.l.state.Draining = true
	if _, err := For(h.c, h.slot).MutateWorkspace(ctx, h.command("draining")); err != nil {
		t.Fatal("a draining ledger refused a connector mutation", err)
	}
	h.l.state.Frozen = true
	_, err = For(h.c, h.slot).MutateWorkspace(ctx, h.command("frozen"))
	boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if len(h.l.claims) != 1 {
		t.Fatal("a refusal claimed", h.l.claims)
	}
}

func TestMutateFinishesSettledBeforeTheEngine(t *testing.T) {
	h := newMutationHarness(t)
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	h.slot.denied = denied
	if _, err := For(h.c, h.slot).MutateWorkspace(context.Background(), h.command("op")); err != denied {
		t.Fatal("admission error was not kept", err)
	}
	if r := h.l.records["op"]; r.pending || !r.settled || r.failure != denied || !r.attempt.Unran() {
		t.Fatal("refused attempt was not settled without an engine")
	}
	h.l.claim = errors.New("claimed")
	h.slot.denied = nil
	if _, err := For(h.c, h.slot).MutateWorkspace(context.Background(), h.command("claimed")); err != h.l.claim || !h.l.records["claimed"].settled {
		t.Fatal("claim refusal", err)
	}
}

// The request limit is what the digester measures: its last byte is admitted,
// the next one is refused, and so is a request it cannot measure. A refusal
// claims no operation ID.
func TestMutateRequestLimit(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    int
		failed  error
		refused bool
	}{
		{name: "exact", size: 512 * 1024},
		{name: "over", size: 512*1024 + 1, refused: true},
		{name: "unmeasured", failed: errors.New("size"), refused: true},
		{name: "no digester", refused: true},
	} {
		h := newMutationHarness(t)
		var measured clientport.MutationDigestInput
		if tc.name == "no digester" {
			h.d.Digester = digestStub(func() clientport.MutationDigester { return nil })
		} else {
			h.d.Digester = digesterOf(sizedDigest{
				size:     tc.size,
				err:      tc.failed,
				measured: &measured,
			})
		}
		c := New(h.d)
		// The route denies after admission, so no engine runs.
		h.slot.denied = errors.New("route")
		_, err := For(c, h.slot).MutateWorkspace(context.Background(), h.command(tc.name))
		if tc.refused {
			boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
			if len(h.l.claims) != 0 {
				t.Fatal(tc.name, "claimed its ID")
			}
			continue
		}
		want := clientport.MutationDigestInput{
			WorkspaceID: "work",
			Operation: mutation.Write{
				RelativePath: "note.md",
				Content:      "new",
			},
		}
		if err != h.slot.denied || len(h.l.claims) != 1 || !reflect.DeepEqual(measured, want) {
			t.Fatal(tc.name, "refused or measured another request", err, measured)
		}
	}
}

type sizedDigest struct {
	testDigest
	size     int
	err      error
	measured *clientport.MutationDigestInput
}

func (d sizedDigest) RequestSize(in clientport.MutationDigestInput) (int, error) {
	*d.measured = in
	return d.size, d.err
}

type versionDigest struct {
	sized    string
	digested string
}

func (d *versionDigest) RequestSize(in clientport.MutationDigestInput) (int, error) {
	d.sized = *in.Operation.(mutation.Write).ExpectedSHA256
	return 0, nil
}

func (d *versionDigest) Digest(in clientport.MutationDigestInput) (string, error) {
	d.digested = *in.Operation.(mutation.Write).ExpectedSHA256
	return d.digested, nil
}

// The lease callback can run after sizing and before the durable claim.
func TestMutatePinsVersionBeforeAdmission(t *testing.T) {
	h := newMutationHarness(t)
	before := strings.Repeat("a", 64)
	hash := before
	digest := &versionDigest{}
	h.d.Digester = digesterOf(digest)
	h.d.Engine = engineOf(h.f.engine(digest))
	h.c = New(h.d)
	cmd := h.command("op")
	cmd.Request.Operation = mutation.Write{
		RelativePath:   "note.md",
		Content:        "new",
		ExpectedSHA256: &hash,
	}
	h.f.lease.hook = func(int) { hash = strings.Repeat("b", 64) }
	h.f.native.run = func(_ context.Context, r clientport.MutateParams) (*mutation.Receipt, error) {
		if err := mutation.CheckPrecondition(r.Operation, &before); err != nil {
			t.Fatal(err)
		}
		return &mutation.Receipt{
			Operation:    "write",
			RelativePath: "note.md",
			Bytes:        3,
			BeforeSHA256: &before,
			AfterSHA256:  writtenHash,
		}, nil
	}
	out, err := For(h.c, h.slot).MutateWorkspace(context.Background(), cmd)
	if err != nil || out.Response.Phase != "completed" || hash == before || h.f.native.calls != 1 || h.f.store.admissions != 1 {
		t.Fatal(out, err)
	}
	if digest.sized != before || digest.digested != before || h.f.store.record.Binding().RequestDigest != before {
		t.Fatalf("sized %s, digested %s, admitted %s", digest.sized, digest.digested, h.f.store.record.Binding().RequestDigest)
	}
}

func TestLostResultAcknowledgementKeepsTheOnlyCopy(t *testing.T) {
	h := newMutationHarness(t)
	h.f.store.saveErr = errors.New("lost acknowledgement")
	on := For(h.c, h.slot)
	ctx := context.Background()
	first, err := on.MutateWorkspace(ctx, h.command("op"))
	if err != nil || first.Response.Publication != "memory_only" {
		t.Fatal(first, err)
	}
	first.Response.Receipt.AfterSHA256 = "discarded"
	readable(h)
	observed, err := on.ObserveMutation(ctx, ObserveMutationQuery{
		OperationID: "op",
		Request: ConnectorObservation{
			WorkspaceID:  "work",
			RelativePath: "note.md",
		},
	})
	if err != nil || observed.Response.Publication != "memory_only" || observed.Response.Receipt.AfterSHA256 != writtenHash {
		t.Fatal(observed, err)
	}
	if ledger.Rests(mutationHeld{h.l}.Entry("op")) || h.f.store.loads != 0 || h.f.store.saves != 1 || h.f.native.calls != 1 || h.f.store.admissions != 1 {
		t.Fatal("cleanup could discard the only copy or inspection repeated an effect")
	}
}

func (s *mutationSlot) ConnectionID() string {
	return s.Host().ConnectionID()
}

// An attempt whose engine was refused holds no engine at all, so the journal is
// known to hold nothing of it.
func TestARefusedEngineLeavesAnUnranAttempt(t *testing.T) {
	h := newMutationHarness(t)
	h.d.Identity = identityOf("other")
	_, err := For(New(h.d), h.slot).MutateWorkspace(context.Background(), h.command("op"))
	requireCode(t, err, "AUTHORITY_TASK_MISMATCH")
	if r := h.l.records["op"]; r.pending || !r.settled || !r.attempt.Unran() || h.f.store.admissions != 0 {
		t.Fatal("a refused engine was retained", r.attempt)
	}
}
