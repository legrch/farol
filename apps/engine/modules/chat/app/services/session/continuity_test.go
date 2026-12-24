package session

// The cases are those the TypeScript continuity adapter was held to, under
// their names. A restart is a new Continuity over the same store.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

var thread = session.Binding{
	OwnerID: "owner-1", TaskID: "thread-1", HostThreadID: "thread-1", SessionID: "thread-1",
	ProviderProfileID: "profile-1", ModelID: "chatgpt-web/model-1", Mode: "model-1",
}

// engine is the provider and the codec of continuity.
type engine struct {
	store    *memory
	effects  []string
	selected session.Source
	summary  []session.SummaryReceipt
	retiring []session.Receipt
	fail     map[string]error
	asked    []session.SummaryAsk
	refusal  string
}

func newEngine(store *memory) *engine {
	return &engine{store: store, selected: session.RetainedAgent, fail: map[string]error{}}
}

func (e *engine) Select(context.Context, session.Binding, session.Variant, []any) (session.Source, error) {
	e.effects = append(e.effects, "select")
	return e.selected, e.fail["select"]
}

func (e *engine) summarize(name string, ask session.SummaryAsk) (session.SummaryReceipt, error) {
	e.effects = append(e.effects, name)
	e.asked = append(e.asked, ask)
	receipt := completed()
	receipt.ProviderOperationID = "provider-" + ask.Request.OperationID
	if len(e.summary) > 0 {
		receipt, e.summary = e.summary[0], e.summary[1:]
	}
	return receipt, e.fail[name]
}

func (e *engine) Request(_ context.Context, ask session.SummaryAsk, _ session.Original) (session.SummaryReceipt, error) {
	return e.summarize("request", ask)
}

func (e *engine) Observe(_ context.Context, ask session.SummaryAsk, _ session.Original) (session.SummaryReceipt, error) {
	return e.summarize("observe", ask)
}

func (e *engine) Known(context.Context, session.SummaryAsk, session.Original) (session.SummaryReceipt, bool, error) {
	return session.SummaryReceipt{}, false, nil
}

func (e *engine) Conclude(context.Context, session.SummaryAsk) error {
	e.effects = append(e.effects, "conclude")
	return e.fail["conclude"]
}

func (e *engine) Retire(context.Context, session.RetirementAsk, session.Original) (session.Receipt, error) {
	e.effects = append(e.effects, "retire")
	receipt := session.Receipt{Outcome: session.ReceiptRetired}
	if len(e.retiring) > 0 {
		receipt, e.retiring = e.retiring[0], e.retiring[1:]
	}
	return receipt, e.fail["retire"]
}

func (e *engine) Build(_ session.HostCompaction, checkpoint session.Envelope, limits session.HandoffLimits) (any, string, error) {
	if limits != handoffLimits() {
		return nil, "LIMITS", nil
	}
	return "replacement of " + checkpoint.CheckpointID, e.refusal, e.fail["build"]
}

func (e *engine) count(name string) int {
	n := 0
	for _, effect := range e.effects {
		if effect == name {
			n++
		}
	}
	return n
}

type ids struct{ next int }

func (i *ids) Checkpoint() (string, error) {
	i.next++
	return "checkpoint-" + string(rune('0'+i.next)), nil
}

type world struct {
	t      *testing.T
	store  *memory
	engine *engine
	ids    *ids
	live   func(string) bool
}

func build(t *testing.T) *world {
	store := newMemory()
	return &world{t: t, store: store, engine: newEngine(store), ids: &ids{}}
}

// start is the product starting over the same durable state.
func (w *world) start() *Continuity {
	w.t.Helper()
	c, err := NewContinuity(ContinuityDependencies{
		Owner: "owner-1", Profile: "profile-1", Live: w.live, Store: w.store, Engine: w.engine,
		Codec: w.engine, Clock: newOutside(), IDs: w.ids, Gate: &sync.Mutex{},
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

func compaction(turn string) ReplaceCommand {
	return ReplaceCommand{session.HostCompaction{
		Variant: session.ReplacementHistory, ThreadID: "thread-1", TurnID: turn, ModelID: "chatgpt-web/model-1",
		SourceBoundary: "message-" + turn, History: []any{session.Object{{Name: "role", Value: "user"}}},
	}}
}

func (w *world) replaces(c *Continuity, turn string) *ReplaceResult {
	w.t.Helper()
	result, err := c.Replace(bg, compaction(turn))
	if err != nil {
		w.t.Fatal(err)
	}
	return result
}

func (w *world) current() session.Session {
	w.t.Helper()
	s, ok := w.store.sessions[thread]
	if !ok {
		w.t.Fatal("no session")
	}
	return s
}

func (w *world) checkpoint() session.Envelope {
	w.t.Helper()
	current := w.current()
	id := current.LastCheckpointID
	if current.Operation != nil {
		id = current.Operation.CheckpointID
	}
	c, ok := w.store.checkpoints["thread-1/"+*id]
	if !ok {
		w.t.Fatal("no checkpoint")
	}
	return c
}

func (w *world) originals() int { return len(w.store.originals) }

func (w *world) phase(phase session.Phase, epoch int64) {
	w.t.Helper()
	if s := w.current(); s.Phase != phase || s.Epoch != epoch {
		w.t.Errorf("%s %d want %s %d", s.Phase, s.Epoch, phase, epoch)
	}
}

func refused(t *testing.T, err error, want Code) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%v want %s", err, want)
	}
}

func TestContinuity(t *testing.T) {
	cases := map[string]func(*testing.T, *world){
		"persists, hands off, confirms, retires and resumes one exact epoch after restart": func(t *testing.T, w *world) {
			var phases []session.Phase
			first := w.start()
			first.compaction.deps.Persisted = func(s session.Session) { phases = append(phases, s.Phase) }
			result := w.replaces(first, "turn-1")
			if result.Replacement != "replacement of checkpoint-1" {
				t.Error(result.Replacement)
			}
			w.phase(session.HandoffOffered, 1)
			operation := w.current().Operation.OperationID
			if len(operation) != len("compact-")+40 || w.engine.asked[0].Request.OperationID != operation {
				t.Error(operation)
			}
			restarted := w.start()
			prepared, err := restarted.Prepare(bg, carrying("turn-2", w.checkpoint()))
			if err != nil {
				t.Fatal(err)
			}
			if prepared.Context == nil || prepared.Context.CheckpointID != "checkpoint-1" {
				t.Errorf("%+v", prepared)
			}
			w.phase(session.Active, 2)
			if w.engine.count("request") != 1 || w.engine.count("observe") != 0 || w.engine.count("retire") != 1 || w.originals() != 0 {
				t.Error(w.engine.effects, w.originals())
			}
			// The repeated request answers from what is stored.
			w.engine.fail["select"] = failed
			if again := w.replaces(restarted, "turn-1"); *again != *result {
				t.Error(again)
			}
			if !slices.Equal(phases, []session.Phase{session.Quiescing, session.CheckpointRequested, session.CheckpointRequested,
				session.Validated, session.DurablyStored, session.HandoffOffered}) {
				t.Error(phases)
			}
		},
		"uses exact canonical history when the retained source is definitely unavailable": func(t *testing.T, w *world) {
			w.engine.selected = session.CanonicalHistory
			w.replaces(w.start(), "turn-1")
			if w.engine.asked[0].Request.Source != session.CanonicalHistory {
				t.Error(w.engine.asked[0])
			}
		},
		"rejects an oversized encoded handoff before offering or retiring it": func(t *testing.T, w *world) {
			w.engine.refusal = string(BudgetExceeded)
			_, err := w.start().Replace(bg, compaction("turn-1"))
			refused(t, err, BudgetExceeded)
			w.phase(session.Blocked, 1)
			_, err = w.start().Replace(bg, compaction("turn-1"))
			refused(t, err, BudgetExceeded)
			if w.engine.count("request") != 1 || w.engine.count("retire") != 0 {
				t.Error(w.engine.effects)
			}
		},
		"answers a codec refusal by its code and a codec fault as a failed preflight": func(t *testing.T, w *world) {
			w.engine.refusal = "HOST_VARIANT_UNSUPPORTED"
			_, err := w.start().Replace(bg, compaction("turn-1"))
			refused(t, err, Code("HOST_VARIANT_UNSUPPORTED"))
			other := build(t)
			other.engine.fail["build"] = failed
			_, err = other.start().Replace(bg, compaction("turn-1"))
			refused(t, err, Code("HOST_HANDOFF_PREFLIGHT_FAILED"))
			// A codec that could not say decides nothing: the checkpoint stays
			// stored and the next request, after a restart too, takes it up.
			other.phase(session.DurablyStored, 1)
			delete(other.engine.fail, "build")
			other.replaces(other.start(), "turn-1")
			if other.engine.count("request") != 1 {
				t.Error(other.engine.effects)
			}
		},
		"preserves an unknown summary outcome without a second submission after restart": func(t *testing.T, w *world) {
			w.engine.summary = []session.SummaryReceipt{{Outcome: session.ReceiptUnknown, Code: "SUMMARY_SUBMISSION_UNRESOLVED"}}
			for range 2 {
				_, err := w.start().Replace(bg, compaction("turn-1"))
				refused(t, err, SummaryUnknown)
			}
			if w.engine.count("request") != 1 || w.engine.count("observe") != 0 {
				t.Error(w.engine.effects)
			}
		},
		"refuses a request whose names the records cannot hold": func(t *testing.T, w *world) {
			for _, change := range []func(*session.HostCompaction){
				func(r *session.HostCompaction) { r.ThreadID = "" },
				func(r *session.HostCompaction) { r.TurnID = "" },
				func(r *session.HostCompaction) { r.ModelID = strings.Repeat("m", 161) },
				func(r *session.HostCompaction) { r.SourceBoundary = "" },
			} {
				cmd := compaction("turn-1")
				change(&cmd.Compaction)
				_, err := w.start().Replace(bg, cmd)
				refused(t, err, RequestInvalid)
			}
			if len(w.store.calls) != 0 {
				t.Error(w.store.calls)
			}
		},
		"refuses a repeated request whose history differs from the kept source": func(t *testing.T, w *world) {
			c := w.start()
			w.replaces(c, "turn-1")
			changed := compaction("turn-1")
			changed.Compaction.History = []any{"other"}
			_, err := c.Replace(bg, changed)
			refused(t, err, SourceChanged)
		},
		"fails closed when the source cannot be kept": func(t *testing.T, w *world) {
			for _, call := range []string{"load", "source", "putSource"} {
				other := build(t)
				other.store.fail = call
				_, err := other.start().Replace(bg, compaction("turn-1"))
				refused(t, err, SourceStoreFailed)
				if other.engine.count("request") != 0 {
					t.Error(call, other.engine.effects)
				}
			}
			w.engine.fail["select"] = failed
			_, err := w.start().Replace(bg, compaction("turn-1"))
			refused(t, err, SourceStoreFailed)
		},
		"answers a failed transition and a missing replacement by name": func(t *testing.T, w *world) {
			w.store.fail = "admit"
			_, err := w.start().Replace(bg, compaction("turn-1"))
			refused(t, err, StateFailed)
			w.store.fail = ""
			w.engine.summary = []session.SummaryReceipt{{Outcome: session.ReceiptNotSubmitted}}
			_, err = w.start().Replace(bg, compaction("turn-1"))
			refused(t, err, CheckpointNotFound)
			w.phase(session.Active, 1)
		},
		"carries corrections through three summary cycles": func(t *testing.T, w *world) {
			c := w.start()
			for cycle, turn := range []string{"turn-1", "turn-3", "turn-5"} {
				result := w.replaces(c, turn)
				if again := w.replaces(c, turn); *again != *result {
					t.Error(again)
				}
				prepared, err := c.Prepare(bg, carrying("turn-after-"+turn, w.checkpoint()))
				if err != nil || prepared.Context.Epoch != int64(cycle+1) {
					t.Fatal(cycle, err)
				}
				w.phase(session.Active, int64(cycle+2))
				if w.engine.count("request") != cycle+1 || w.engine.count("retire") != cycle+1 {
					t.Error(w.engine.effects)
				}
			}
		},
		"does not let one task wait for another": func(t *testing.T, w *world) {
			c := w.start()
			end, err := c.turn(bg, "thread-1")
			if err != nil {
				t.Fatal(err)
			}
			other := compaction("turn-1")
			other.Compaction.ThreadID = "thread-2"
			if _, err := c.Replace(bg, other); err != nil {
				t.Fatal(err)
			}
			canceled, cancel := context.WithCancel(bg)
			cancel()
			if _, err := c.Replace(canceled, compaction("turn-1")); !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
			waiting := &watched{Context: bg, asked: make(chan struct{})}
			done := make(chan error)
			go func() { _, err := c.Replace(waiting, compaction("turn-1")); done <- err }()
			<-waiting.asked
			if w.engine.count("request") != 1 {
				t.Error("ran beside the other call")
			}
			end()
			if err := <-done; err != nil {
				t.Error(err)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, build(t)) })
	}
}

func TestContinuityNeedsAnOwnerAndAProfile(t *testing.T) {
	for _, deps := range []ContinuityDependencies{{Owner: "o"}, {Profile: "p"}} {
		_, err := NewContinuity(deps)
		refused(t, err, OptionsInvalid)
	}
}

// The mode is the last segment of the model, and the identifiers are those the
// TypeScript provider derives from the same words.
func TestNamesBindingsAndOperationsAsTypeScriptDoes(t *testing.T) {
	c := build(t).start()
	for model, mode := range map[string]string{"chatgpt-web/model-1": "model-1", "plain": "plain", "a/": "default"} {
		if got := c.binding("thread-1", model); got.Mode != mode {
			t.Errorf("%s: %s", model, got.Mode)
		}
	}
	// node -p 'require("crypto").createHash("sha256").update(JSON.stringify(["t","u","<b>\u2028"])).digest("hex").slice(0,40)'
	if got := operationID("t", "u", "<b>\u2028"); got != "compact-80224c0ca10e867c63c5fc3dcc6afb83ca4bbf1f" {
		t.Error(got)
	}
}

// The desktop applies the same limits; its test reads the same file.
func TestHandoffLimitsAreThoseBothSidesShare(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/handoff-limits.json")
	if err != nil {
		t.Fatal(err)
	}
	var shared struct {
		Content      int `json:"maximumCheckpointContentBytes"`
		RetainedTail int `json:"retainedTailMaximumBytes"`
		Handoff      int `json:"maximumHandoffBytes"`
		NextPrompt   int `json:"maximumNextPromptCharacters"`
	}
	if err := json.Unmarshal(raw, &shared); err != nil {
		t.Fatal(err)
	}
	got, err := (&Continuity{}).Limits(context.Background(), LimitsQuery{})
	if err != nil || got.Limits != session.HandoffLimits(shared) {
		t.Fatalf("%+v %v", got, err)
	}
}
