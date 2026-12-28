package selftest

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// engineDouble is an owner engine of the functions it is given.
type engineDouble struct {
	capability.SelfTestEngine
	create  func(context.Context, string, store.StagedMutableWorkspace) (*client.SelfTestScratch, error)
	observe func(context.Context, string, string) (*client.SelfTestScratch, error)
	remove  func(context.Context, string, store.ScratchCleanupWorkspace) (*client.SelfTestRemoval, error)
}

func (e *engineDouble) Create(ctx context.Context, workspace string, stage store.StagedMutableWorkspace) (*client.SelfTestScratch, error) {
	return e.create(ctx, workspace, stage)
}
func (e *engineDouble) Observe(ctx context.Context, workspace, path string) (*client.SelfTestScratch, error) {
	return e.observe(ctx, workspace, path)
}
func (e *engineDouble) Remove(ctx context.Context, workspace string, worker store.ScratchCleanupWorkspace) (*client.SelfTestRemoval, error) {
	return e.remove(ctx, workspace, worker)
}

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

func (e *scratchEngineDouble) authorize(context.Context) (capability.SelfTestEngines, error) {
	e.authorized++
	if e.authorizeErr != nil {
		return nil, e.authorizeErr
	}
	return func(_ context.Context, _ uint64, native store.MutableWorkspace) (capability.SelfTestEngine, error) {
		e.builds++
		if e.buildErr != nil {
			return nil, e.buildErr
		}
		return &engineDouble{
			create: func(ctx context.Context, workspace string, staged store.StagedMutableWorkspace) (*client.SelfTestScratch, error) {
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
				out := &client.SelfTestScratch{Phase: e.phase, Publication: "durable", Receipt: e.receipt, OperationID: "created"}
				if e.receipt {
					out.Directory = receipt.Directory
				}
				return out, e.createErr
			},
			observe: func(context.Context, string, string) (*client.SelfTestScratch, error) {
				return &client.SelfTestScratch{Scratch: scratchRequest(original, "work").Operation.(mutation.Scratch).Binding, OperationID: "engine"}, nil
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
	observer := func(context.Context, string, string) (*client.SelfTestScratch, error) {
		cold++
		return &client.SelfTestScratch{Scratch: binding, OperationID: "cold"}, nil
	}
	query := ObserveScratchQuery{OperationID: original, Workspace: "work", Generation: 1, Observer: observer, Invalid: invalid, Unavailable: storeUnavailable}
	failure := errors.New("original failure")
	for name, c := range map[string]struct {
		edit     func(*harness, *ObserveScratchQuery)
		want     error
		response string
	}{
		"absent":        {func(*harness, *ObserveScratchQuery) {}, nil, "cold"},
		"crossed":       {func(h *harness, q *ObserveScratchQuery) { h.admit(t, nil, original); q.Workspace = "other" }, errInvalid, ""},
		"pending":       {func(h *harness, _ *ObserveScratchQuery) { h.admit(t, nil, original) }, errStore, ""},
		"too new":       {func(_ *harness, q *ObserveScratchQuery) { q.Generation = mutation.MaxSafeInteger + 1 }, errInvalid, ""},
		"ended unknown": {func(h *harness, _ *ObserveScratchQuery) { h.admit(t, nil, original); h.finish(nil, nil) }, errStore, ""},
		"ended refused": {func(h *harness, _ *ObserveScratchQuery) { h.admit(t, nil, original); h.finish(nil, failure) }, failure, ""},
		"ended by engine": {func(h *harness, _ *ObserveScratchQuery) {
			h.admit(t, nil, original)
			h.finish(observingEngine(binding), nil)
		}, nil, "engine"},
		"another scratch": {func(_ *harness, q *ObserveScratchQuery) { q.OperationID = other }, errInvalid, ""},
		"an ordinary edit": {func(h *harness, _ *ObserveScratchQuery) {
			h.admit(t, nil, original)
			h.finish(observingEngine(mutation.ScratchBinding{}), nil)
		}, errInvalid, ""},
		"no ports": {func(_ *harness, q *ObserveScratchQuery) { q.Observer = nil }, ErrUnavailable, ""},
	} {
		h := newHarness(t, context.Background())
		q := query
		c.edit(h, &q)
		out, err := h.v.ObserveScratch(context.Background(), q)
		if !errors.Is(err, c.want) || (out != nil) != (c.response != "") || out != nil && out.Outcome.OperationID != c.response {
			t.Fatal(name, out, err)
		}
	}
}

func TestObserveScratchRejectsOrdinaryAndCrossedRecords(t *testing.T) {
	binding := scratchRequest(original, "work").Operation.(mutation.Scratch).Binding
	for name, c := range map[string]struct {
		out *client.SelfTestScratch
		ok  bool
	}{
		"ordinary mutation": {&client.SelfTestScratch{}, false},
		"another scratch":   {&client.SelfTestScratch{Scratch: scratchRequest(other, "work").Operation.(mutation.Scratch).Binding}, false},
		"nothing":           {nil, false},
		"the original":      {&client.SelfTestScratch{Scratch: binding}, true},
	} {
		h := newHarness(t, context.Background())
		out, err := h.v.ObserveScratch(context.Background(), ObserveScratchQuery{OperationID: original, Workspace: "work", Generation: 1, Invalid: invalid, Unavailable: storeUnavailable,
			Observer: func(context.Context, string, string) (*client.SelfTestScratch, error) { return c.out, nil }})
		if (err == nil) != c.ok || c.ok && out.Outcome != c.out || !c.ok && !errors.Is(err, errInvalid) {
			t.Fatal(name, out, err)
		}
	}
}

// observingEngine observes a scratch of binding.
func observingEngine(binding mutation.ScratchBinding) *engineDouble {
	return &engineDouble{observe: func(context.Context, string, string) (*client.SelfTestScratch, error) {
		return &client.SelfTestScratch{Scratch: binding, OperationID: "engine"}, nil
	}}
}

// finish ends original's pending attempt with engine and failure.
func (h *harness) finish(engine *engineDouble, failure error) {
	var kept any
	if engine != nil {
		kept = engine
	}
	_, _ = h.v.FinishScratch(context.Background(), FinishScratchCommand{OperationID: original, Engine: kept, Failure: failure, Settled: true})
}
