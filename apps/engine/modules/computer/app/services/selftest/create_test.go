package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// scratchEngineDouble stages the creation through the staged workspace it
// is built over, as the owner engine does, then answers phase durably.
type scratchEngineDouble struct {
	builds, creates int
	phase           string
	receipt         bool
	buildErr        error
	createErr       error
	authorizeErr    error
	authorized      int
}

func (e *scratchEngineDouble) authorize(context.Context) (ScratchEngines, error) {
	e.authorized++
	if e.authorizeErr != nil {
		return nil, e.authorizeErr
	}
	return func(_ context.Context, _ uint64, native store.MutableWorkspace) (*ScratchEngine, error) {
		e.builds++
		if e.buildErr != nil {
			return nil, e.buildErr
		}
		staged := native.(store.StagedMutableWorkspace)
		return &ScratchEngine{
			Create: func(ctx context.Context, workspace string) (*ScratchOutcome, error) {
				e.creates++
				m, err := staged.BeginStage(ctx, scratchRequest(original, workspace))
				if err != nil {
					return nil, err
				}
				defer m.Release()
				receipt, err := m.Execute(ctx)
				if err != nil {
					return nil, err
				}
				out := &ScratchOutcome{Phase: e.phase, Publication: "durable", Receipt: e.receipt, Response: "created"}
				if e.receipt {
					out.Directory = receipt.Directory
				}
				return out, e.createErr
			},
			Observe: func(context.Context, string, string) (*ScratchOutcome, error) {
				return &ScratchOutcome{Scratch: scratchRequest(original, "work").Operation.(mutation.Scratch).Binding, Response: "engine"}, nil
			}}, nil
	}, nil
}

func createCommand(run *Run, native StagedNative, e *scratchEngineDouble) CreateScratchCommand {
	return CreateScratchCommand{Run: run, OperationID: original, Workspace: "work", Generation: "1", Native: native, Authorize: e.authorize, Invalid: invalid, Unavailable: storeUnavailable}
}

func heldNative(hold *closingCustody) *stagedNativeDouble {
	return &stagedNativeDouble{receipt: &store.MutationReceipt{Directory: identity, ScratchDirectory: hold}}
}

func TestCreateScratchRefusesBeforeAnyEffect(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*harness, *CreateScratchCommand)
		want error
	}{
		"cancelled":  {cancelled, func(*harness, *CreateScratchCommand) {}, errInvalid},
		"operation":  {context.Background(), func(_ *harness, c *CreateScratchCommand) { c.OperationID = "../x" }, errInvalid},
		"workspace":  {context.Background(), func(_ *harness, c *CreateScratchCommand) { c.Workspace = "" }, errInvalid},
		"generation": {context.Background(), func(_ *harness, c *CreateScratchCommand) { c.Generation = "x" }, errInvalid},
		"no native":  {context.Background(), func(_ *harness, c *CreateScratchCommand) { c.Native = nil }, errStore},
		"reserved":   {context.Background(), func(h *harness, _ *CreateScratchCommand) { h.l.state.Reserved = true }, errStore},
		"run beside": {context.Background(), func(h *harness, _ *CreateScratchCommand) { h.begin(t) }, errStore},
		"stage held": {context.Background(), func(h *harness, _ *CreateScratchCommand) { h.v.s.stagePending = true }, errStore},
		"no ports":   {context.Background(), func(_ *harness, c *CreateScratchCommand) { c.Authorize = nil }, ErrUnavailable},
		"ceiling": {context.Background(), func(h *harness, _ *CreateScratchCommand) {
			for i := 0; i < ledger.Capacity; i++ {
				h.l.records[string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676))] = &recordDouble{settled: true}
			}
		}, errStore},
		"authorization": {context.Background(), func(_ *harness, c *CreateScratchCommand) {
			c.Authorize = (&scratchEngineDouble{authorizeErr: errInvalid}).authorize
		}, errInvalid},
	} {
		h := newHarness(t, context.Background())
		native, e := heldNative(&closingCustody{}), &scratchEngineDouble{phase: "completed", receipt: true}
		cmd := createCommand(nil, native, e)
		c.edit(h, &cmd)
		if out, err := h.v.CreateScratch(c.ctx, cmd); out != nil || !errors.Is(err, c.want) {
			t.Fatal(name, out, err)
		}
		if h.l.records[original] != nil || len(h.l.claims) != 0 || e.builds != 0 || native.creates != 0 {
			t.Fatal("a refused creation reached the ledger or an effect", name)
		}
	}
}

func TestCreateScratchFinishesARefusedClaimSettled(t *testing.T) {
	h := newHarness(t, context.Background())
	claim := errors.New("claim refused")
	h.l.claimErr = claim
	native, e := heldNative(&closingCustody{}), &scratchEngineDouble{phase: "completed", receipt: true}
	if out, err := h.v.CreateScratch(context.Background(), createCommand(nil, native, e)); out != nil || err != claim {
		t.Fatal("claim refusal", out, err)
	}
	r := h.l.records[original]
	if r == nil || r.pending || !r.settled || r.failure != claim || e.builds != 0 || native.creates != 0 {
		t.Fatal("refused claim not finished settled before any effect", r)
	}
}

func TestCreateScratchKeepsTheRunsCustodyOrClosesIt(t *testing.T) {
	for _, c := range []struct {
		name      string
		run       bool
		phase     string
		receipt   bool
		closeErr  error
		buildErr  error
		createErr error
		settled   bool
		created   bool
		kept      bool
		closes    int
		want      error
		outcome   bool
	}{
		{name: "run completed", run: true, phase: "completed", receipt: true, settled: true, created: true, kept: true, outcome: true},
		{name: "standalone completed", phase: "completed", receipt: true, settled: true, created: true, closes: 1, outcome: true},
		{name: "standalone failed", phase: "failed", settled: true, closes: 1, outcome: true},
		{name: "run without receipt", run: true, phase: "completed", closes: 1, want: errStore, outcome: true},
		{name: "close lost", phase: "completed", receipt: true, closeErr: errors.New("close"), closes: 1, want: errStore, outcome: true},
		{name: "unpublished", phase: "prepared", receipt: true, closes: 1, outcome: true},
		{name: "engine refused", buildErr: errInvalid, settled: true, want: errInvalid},
		{name: "creation unknown", run: true, phase: "completed", receipt: true, createErr: errors.New("lost"), closes: 1, outcome: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, context.Background())
			var run *Run
			if c.run {
				run = h.begin(t)
			}
			hold := &closingCustody{closeErr: c.closeErr}
			native := heldNative(hold)
			e := &scratchEngineDouble{phase: c.phase, receipt: c.receipt, buildErr: c.buildErr, createErr: c.createErr}
			out, err := h.v.CreateScratch(context.Background(), createCommand(run, native, e))
			want := c.want
			if c.createErr != nil {
				want = c.createErr
			}
			if !errors.Is(err, want) || (out != nil && out.Outcome != nil) != c.outcome || hold.closes != c.closes {
				t.Fatal("outcome", out, err, hold.closes)
			}
			r := h.l.records[original]
			if r == nil || r.pending || r.settled != c.settled || AttemptFixtureOf(r.attempt).Created != c.created {
				t.Fatal("record", r)
			}
			if c.run && (RunFixtureOf(run).ScratchCustody != nil) != c.kept {
				t.Fatal("custody", RunFixtureOf(run).ScratchCustody)
			}
			if engine := AttemptFixtureOf(r.attempt).Engine; (engine != nil) != (c.buildErr == nil) {
				t.Fatal("engine kept for observation", engine)
			}
			if again, err := h.v.CreateScratch(context.Background(), createCommand(run, native, e)); again != nil || err == nil || native.creates > 1 {
				t.Fatal("creation repeated", again, err)
			}
		})
	}
}

func TestObserveScratchReadsTheOriginalAttemptOnly(t *testing.T) {
	binding := scratchRequest(original, "work").Operation.(mutation.Scratch).Binding
	cold := 0
	observer := func(context.Context, string, string) (*ScratchOutcome, error) {
		cold++
		return &ScratchOutcome{Scratch: binding, Response: "cold"}, nil
	}
	query := ObserveScratchQuery{OperationID: original, Workspace: "work", Generation: 1, Observer: observer, Invalid: invalid, Unavailable: storeUnavailable}
	failure := errors.New("original failure")
	for name, c := range map[string]struct {
		edit     func(*harness, *ObserveScratchQuery)
		want     error
		response any
	}{
		"absent":        {func(*harness, *ObserveScratchQuery) {}, nil, "cold"},
		"crossed":       {func(h *harness, q *ObserveScratchQuery) { h.admit(t, nil, original); q.Workspace = "other" }, errInvalid, nil},
		"pending":       {func(h *harness, _ *ObserveScratchQuery) { h.admit(t, nil, original) }, errStore, nil},
		"too new":       {func(_ *harness, q *ObserveScratchQuery) { q.Generation = mutation.MaxSafeInteger + 1 }, errInvalid, nil},
		"ended unknown": {func(h *harness, _ *ObserveScratchQuery) { h.admit(t, nil, original); h.finish(nil, nil) }, errStore, nil},
		"ended refused": {func(h *harness, _ *ObserveScratchQuery) { h.admit(t, nil, original); h.finish(nil, failure) }, failure, nil},
		"ended by engine": {func(h *harness, _ *ObserveScratchQuery) {
			h.admit(t, nil, original)
			h.finish(observingEngine(binding), nil)
		}, nil, "engine"},
		"another scratch": {func(_ *harness, q *ObserveScratchQuery) { q.OperationID = other }, errInvalid, nil},
		"an ordinary edit": {func(h *harness, _ *ObserveScratchQuery) {
			h.admit(t, nil, original)
			h.finish(observingEngine(mutation.ScratchBinding{}), nil)
		}, errInvalid, nil},
		"no ports": {func(_ *harness, q *ObserveScratchQuery) { q.Observer = nil }, ErrUnavailable, nil},
	} {
		h := newHarness(t, context.Background())
		q := query
		c.edit(h, &q)
		out, err := h.v.ObserveScratch(context.Background(), q)
		if !errors.Is(err, c.want) || (out != nil) != (c.response != nil) || out != nil && out.Outcome.Response != c.response {
			t.Fatal(name, out, err)
		}
	}
}

func TestObserveScratchRejectsOrdinaryAndCrossedRecords(t *testing.T) {
	binding := scratchRequest(original, "work").Operation.(mutation.Scratch).Binding
	for name, c := range map[string]struct {
		out *ScratchOutcome
		ok  bool
	}{
		"ordinary mutation": {&ScratchOutcome{}, false},
		"another scratch":   {&ScratchOutcome{Scratch: scratchRequest(other, "work").Operation.(mutation.Scratch).Binding}, false},
		"nothing":           {nil, false},
		"the original":      {&ScratchOutcome{Scratch: binding}, true},
	} {
		h := newHarness(t, context.Background())
		out, err := h.v.ObserveScratch(context.Background(), ObserveScratchQuery{OperationID: original, Workspace: "work", Generation: 1, Invalid: invalid, Unavailable: storeUnavailable,
			Observer: func(context.Context, string, string) (*ScratchOutcome, error) { return c.out, nil }})
		if (err == nil) != c.ok || c.ok && out.Outcome != c.out || !c.ok && !errors.Is(err, errInvalid) {
			t.Fatal(name, out, err)
		}
	}
}

// observingEngine observes a scratch of binding.
func observingEngine(binding mutation.ScratchBinding) *ScratchEngine {
	return &ScratchEngine{Observe: func(context.Context, string, string) (*ScratchOutcome, error) {
		return &ScratchOutcome{Scratch: binding, Response: "engine"}, nil
	}}
}

// finish ends original's pending attempt with engine and failure.
func (h *harness) finish(engine *ScratchEngine, failure error) {
	var kept any
	if engine != nil {
		kept = engine
	}
	_, _ = h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: kept, Failure: failure, Settled: true})
}
