package mutation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/ledger"
)

// mutationLedger is one root's operation ledger for mutation attempts.
type mutationLedger struct {
	gate    sync.Mutex
	state   ledger.State
	scratch bool
	records map[string]*mutationRecord
	claims  []string
	claim   error
}

type mutationRecord struct {
	attempt          *Attempt
	pending, settled bool
	failure          error
}

func (l *mutationLedger) Admit(_ context.Context, a repo.LedgerAdmission[*Attempt]) (ledger.Refusal, error) {
	refusal := ledger.Admitted
	l.With(func(held repo.LedgerHeld[*Attempt]) {
		if refusal = a.Decide(held); refusal == ledger.Admitted {
			l.records[a.OperationID] = &mutationRecord{attempt: a.Attempt, pending: true}
		}
	})
	if refusal != ledger.Admitted {
		return refusal, nil
	}
	l.claims = append(l.claims, a.OperationID)
	return refusal, l.claim
}

func (l *mutationLedger) With(fn func(repo.LedgerHeld[*Attempt])) {
	l.gate.Lock()
	defer l.gate.Unlock()
	fn(mutationHeld{l})
}

type mutationHeld struct{ l *mutationLedger }

func (h mutationHeld) Attempt(id string) (*Attempt, bool) {
	r := h.l.records[id]
	if r == nil {
		return nil, false
	}
	return r.attempt, true
}
func (h mutationHeld) Entry(id string) ledger.Entry {
	r := h.l.records[id]
	if r == nil {
		return ledger.Entry{Missing: true}
	}
	return ledger.Entry{Phase: ledger.PhaseOf(r.pending, r.settled)}
}
func (h mutationHeld) Failure(id string) error { return h.l.records[id].failure }
func (h mutationHeld) Finish(id string, o ledger.Outcome) {
	r := h.l.records[id]
	r.failure, r.pending, r.settled = o.Failure, false, o.Settled
}
func (h mutationHeld) Fail(id string, err error)      { h.l.records[id].failure = err }
func (h mutationHeld) Settle(id string, settled bool) { h.l.records[id].settled = settled }
func (h mutationHeld) State() *ledger.State           { return &h.l.state }
func (h mutationHeld) ScratchPending() bool           { return h.l.scratch }
func (h mutationHeld) Len() int                       { return len(h.l.records) }
func (h mutationHeld) Entries() ledger.Entries        { return func(func(ledger.Entry) bool) {} }
func (h mutationHeld) Records() func(func(string, ledger.Entry, *repo.RunToken) bool) {
	return func(func(string, ledger.Entry, *repo.RunToken) bool) {}
}
func (h mutationHeld) Attempts() func(func(string, *Attempt) bool) {
	return func(func(string, *Attempt) bool) {}
}

// mutationSlot is one live slot whose route admits the fixture's lease.
type mutationSlot struct {
	lease  Execution
	ready  bool
	denied error
}

func (s *mutationSlot) Host() repo.ConnectorHost {
	return repo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", ConnectorGeneration: 2}
}
func (s *mutationSlot) Publication() connector.Publication {
	return connector.Publication{Generation: "7"}
}
func (s *mutationSlot) Execution() connector.Execution { return connector.Execution{Generation: "90"} }
func (s *mutationSlot) Binding() connector.Binding     { return connector.Binding{} }
func (s *mutationSlot) Sealed() authority.Approval     { return authority.Approval{} }
func (s *mutationSlot) Routed() bool                   { return s.ready }
func (s *mutationSlot) Ready() bool                    { return s.ready }
func (s *mutationSlot) Current(_ context.Context, inspect func(bool) error) error {
	return inspect(true)
}
func (s *mutationSlot) Admit(context.Context, authority.Capability) (capability.Execution, error) {
	if s.denied != nil {
		return nil, s.denied
	}
	return s.lease, nil
}

type mutationHarness struct {
	f    executionFixture
	l    *mutationLedger
	d    ConnectorDependencies
	c    *Connector
	slot *mutationSlot
}

func newMutationHarness(t *testing.T) *mutationHarness {
	t.Helper()
	f := newExecutionFixture(t)
	l := &mutationLedger{records: map[string]*mutationRecord{}}
	d := ConnectorDependencies{Ledger: l, OwnerID: "owner", ComputerID: "computer", ProfileID: "profile", Repository: f.store, Native: f.native,
		Digester: testDigest{}, Clock: f.clock, Gate: func() Gate { return &sync.Mutex{} }, Valid: func(v string) bool { return v != "" && v != "bad id" }}
	return &mutationHarness{f: f, l: l, d: d, c: NewConnector(d), slot: &mutationSlot{lease: f.lease, ready: true}}
}

func (h *mutationHarness) command(id string) MutateCommand {
	return MutateCommand{Slot: h.slot, OperationID: id, CallID: "call", Request: ConnectorCommand{WorkspaceID: "work", Operation: Write{RelativePath: "note.md", Content: "new"}}}
}

func boundaryCode(t *testing.T, err error, code string) {
	t.Helper()
	var marked *Boundary
	if !errors.As(err, &marked) {
		t.Fatalf("not a boundary error: %v", err)
	}
	requireCode(t, marked.Err, code)
}

func TestMutateRunsOnceAndKeepsItsEngine(t *testing.T) {
	h := newMutationHarness(t)
	out, err := h.c.Mutate(context.Background(), h.command("op"))
	if err != nil || out.Response == nil || out.Response.OperationID != "op" || len(h.l.claims) != 1 {
		t.Fatal("mutation", out, err)
	}
	r := h.l.records["op"]
	if r.pending || r.attempt.Service() == nil || r.attempt.Workspace() != "work" || r.attempt.Path() != "note.md" || r.attempt.Generation() != 7 || r.settled != settled(out.Response, nil) {
		t.Fatal("finished attempt lost its engine or target")
	}
	if _, err := h.c.Mutate(context.Background(), h.command("op")); len(h.l.claims) != 1 {
		t.Fatal("a consumed operation was admitted again", err)
	} else {
		boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	}
}

func TestMutateRefusalsBeforeTheEngine(t *testing.T) {
	ctx := context.Background()
	h := newMutationHarness(t)
	bad := h.command("bad id")
	_, err := h.c.Mutate(ctx, bad)
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
	run := h.command("run")
	run.Run = &Run{Workspace: "work", OperationID: "run"}
	_, err = h.c.Mutate(ctx, run)
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
	h.l.scratch = true
	_, err = h.c.Mutate(ctx, h.command("staged"))
	boundaryCode(t, err, "COMPUTER_MUTATION_IN_PROGRESS")
	h.l.scratch, h.l.state.Draining = false, true
	if _, err := h.c.Mutate(ctx, h.command("draining")); err != nil {
		t.Fatal("a draining ledger refused a connector mutation", err)
	}
	h.l.state.Frozen = true
	_, err = h.c.Mutate(ctx, h.command("frozen"))
	boundaryCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if len(h.l.claims) != 1 {
		t.Fatal("a refusal claimed", h.l.claims)
	}
}

func TestMutateFinishesSettledBeforeTheEngine(t *testing.T) {
	h := newMutationHarness(t)
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	h.slot.denied = denied
	if _, err := h.c.Mutate(context.Background(), h.command("op")); err != denied {
		t.Fatal("admission error was not kept", err)
	}
	if r := h.l.records["op"]; r.pending || !r.settled || r.failure != denied || r.attempt.Service() != nil {
		t.Fatal("refused attempt was not settled without an engine")
	}
	h.l.claim = errors.New("claimed")
	h.slot.denied = nil
	if _, err := h.c.Mutate(context.Background(), h.command("claimed")); err != h.l.claim || !h.l.records["claimed"].settled {
		t.Fatal("claim refusal", err)
	}
}

func TestUnsettledAndBoundaryUnwrap(t *testing.T) {
	cause := errors.New("cause")
	if !errors.Is(&Unsettled{Cause: &Boundary{Err: cause}}, cause) || (&Boundary{}).Error() == "" || (&Unsettled{}).Error() != "connector_mutation_unsettled" {
		t.Fatal("markers")
	}
	if _, kind := target(Remove{RelativePath: "x"}); kind != "remove" {
		t.Fatal("target kind")
	}
	if settled(&ConnectorResult{Publication: "durable", Phase: "completed"}, nil) != true || settled(&ConnectorResult{Publication: "memory", Phase: "completed"}, nil) {
		t.Fatal("settlement")
	}
}

// The request limit counts the encoded bytes, HTML escapes included: "<" costs
// six. The frame below is the request around its content.
func TestMutateRequestLimitCountsEncodedBytes(t *testing.T) {
	const frame = `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":null}}`
	room := 512*1024 - len(frame)
	content := strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	h := newMutationHarness(t)
	over := h.command("over")
	over.Request.Operation = Write{RelativePath: "note.md", Content: content + "x"}
	_, err := h.c.Mutate(context.Background(), over)
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
	exact := h.command("exact")
	exact.Request.Operation = Write{RelativePath: "note.md", Content: content}
	if _, err := h.c.Mutate(context.Background(), exact); err != nil || len(h.l.claims) != 1 {
		t.Fatal("the exact limit was refused", err)
	}
}

// The bytes of the request Mutate encodes, for every operation.
func TestMutateRequestGoldenBytes(t *testing.T) {
	sha, empty := "digest", ""
	for _, tc := range []struct {
		name      string
		operation Operation
		want      string
	}{
		{"WriteNew", Write{RelativePath: "a<b>&c\u2028ж.md", Content: "<&>\n"}, `{"WorkspaceID":"work","Operation":{"RelativePath":"a\u003cb\u003e\u0026c\u2028ж.md","Content":"\u003c\u0026\u003e\n","ExpectedSHA256":null}}`},
		{"WriteExpected", Write{RelativePath: "note.md", ExpectedSHA256: &sha}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":"digest"}}`},
		{"WriteEmptyExpected", Write{RelativePath: "note.md", ExpectedSHA256: &empty}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Content":"","ExpectedSHA256":""}}`},
		{"Edit", Edit{RelativePath: "note.md", Edits: []TextEdit{{OldText: "<", NewText: "&"}}, ExpectedSHA256: sha}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Edits":[{"OldText":"\u003c","NewText":"\u0026"}],"ExpectedSHA256":"digest"}}`},
		{"EditNil", Edit{}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","Edits":null,"ExpectedSHA256":""}}`},
		{"EditEmpty", Edit{Edits: []TextEdit{}}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","Edits":[],"ExpectedSHA256":""}}`},
		{"Remove", Remove{RelativePath: "note.md", ExpectedSHA256: sha}, `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","ExpectedSHA256":"digest"}}`},
		{"RemoveEmpty", Remove{}, `{"WorkspaceID":"work","Operation":{"RelativePath":"","ExpectedSHA256":""}}`},
	} {
		got, err := json.Marshal(ConnectorCommand{WorkspaceID: "work", Operation: tc.operation})
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
	}
}

// An edit is measured by the same limit, its text escaped the same way.
func TestMutateRequestLimitCountsEncodedEditBytes(t *testing.T) {
	hash := strings.Repeat("a", 64)
	frame := `{"WorkspaceID":"work","Operation":{"RelativePath":"note.md","Edits":[{"OldText":"a","NewText":""}],"ExpectedSHA256":"` + hash + `"}}`
	room := 512*1024 - len(frame)
	content := strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
	h := newMutationHarness(t)
	edit := func(text string) Edit {
		return Edit{RelativePath: "note.md", Edits: []TextEdit{{OldText: "a", NewText: text}}, ExpectedSHA256: hash}
	}
	over := h.command("over")
	over.Request.Operation = edit(content + "x")
	_, err := h.c.Mutate(context.Background(), over)
	boundaryCode(t, err, "COMPUTER_INVALID_REQUEST")
	if len(h.l.claims) != 0 {
		t.Fatal("a refused request claimed its ID")
	}
	exact := h.command("exact")
	exact.Request.Operation = edit(content)
	// The route denies after admission, so the double never runs the edit.
	h.slot.denied = errors.New("route")
	if _, err := h.c.Mutate(context.Background(), exact); err != h.slot.denied || len(h.l.claims) != 1 {
		t.Fatal("the exact limit was refused", err)
	}
}
