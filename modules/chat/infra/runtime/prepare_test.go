package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	cp "github.com/legrch/farol/modules/chat/app/services/checkpoint"
	cb "github.com/legrch/farol/modules/chat/domain/budget"
	"github.com/legrch/farol/modules/chat/domain/inference"
	ms "github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/runtime"
)

func TestActualStrictWirePreflightRejectsProducerJSONBeforeOwnerEffects(t *testing.T) {
	for _, arguments := range []string{`{"a":1,"a":2}`, `{"a":"\ud800"}`, `{"nested":{"a":1,"a":2}}`} {
		t.Run(arguments, func(t *testing.T) {
			f := newFixture(t)
			// This is actual original history, not an edited materialization. CONTEXT's
			// JSON grammar accepts these; actual planresponses strict grammar refuses.
			f.source.value.Events[5].Text = arguments
			service, err := cp.New(cp.Dependencies{Gate: gate.New(), Source: f.source, Digests: intent.SHA256{}, Estimator: estimator{}, Codec: codec.Checkpoint{}})
			if err != nil {
				t.Fatal(err)
			}
			prepared, err := service.Prepare(context.Background(), cp.PrepareCommand{Binding: f.source.value.Binding, CheckpointID: "strict-checkpoint", OperationID: "strict-operation", Policy: f.policy})
			if err != nil {
				t.Fatal(err)
			}
			projection, err := service.MaterializePlan(context.Background(), cp.MaterializePlanQuery{Prepared: prepared.Prepared, Binding: f.source.value.Binding})
			if err != nil {
				t.Fatal(err)
			}
			view, err := projection.Plan.View(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			c := f.capture
			c.Plan = projection.Plan
			s := c.Estimate.Snapshot()
			s.Estimate.InputTokens.Value = view.Receipt.EstimatedTokens
			c.Estimate, err = ms.CaptureEstimate(c.Resolved, view.Receipt.InputHash, s.Observation, s.Estimate)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = runtime.Prepare(context.Background(), c, intent.SHA256{}); !errors.Is(err, inference.Invalid) {
				t.Fatalf("strict actual wire accepted: %v", err)
			}
			if f.ledger.calls != 0 || f.credentials.calls != 0 || f.writer.calls != 0 || f.publication.calls != 0 {
				t.Fatal("invalid original wire entered owner effects")
			}
		})
	}
}

func TestRuntimePrepareRejectsForeignOriginalSessionAndMalformedBinding(t *testing.T) {
	for _, kind := range []string{"foreign session", "invalid operation", "zero deadline", "unrepresentable deadline", "different context hash", "no plan", "typed nil plan"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			c := f.capture
			switch kind {
			case "foreign session":
				c.Binding.SessionID = "foreign-session"
			case "invalid operation":
				c.Binding.OperationID = "invalid operation"
			case "zero deadline":
				c.Binding.DeadlineMillis = 0
			case "unrepresentable deadline":
				c.Binding.DeadlineMillis = ^uint64(0)
			case "different context hash":
				c.Binding.Context = f.prepared.Reference().Binding.Context
				c.Binding.Context.InputHash = strings.Repeat("b", 64)
			case "no plan":
				c.Plan = nil
			case "typed nil plan":
				var absent *cp.PlanMaterialization
				c.Plan = absent
			}
			if _, err := runtime.Prepare(context.Background(), c, intent.SHA256{}); !errors.Is(err, inference.Invalid) {
				t.Fatalf("invalid original binding accepted: %v", err)
			}
			if f.ledger.calls != 0 || f.credentials.calls != 0 || f.writer.calls != 0 {
				t.Fatal("invalid binding entered effects")
			}
		})
	}
}

func TestRuntimePreservesOriginalInstructionWithoutInventingTurn(t *testing.T) {
	f := newFixture(t)
	events := append([]cb.Event{{ID: "instruction", Sequence: 1, Kind: cb.Instruction, Text: "original system instruction"}}, f.source.value.Events...)
	for i := 1; i < len(events); i++ {
		events[i].Sequence++
	}
	f.source.value.Events = events
	service, err := cp.New(cp.Dependencies{Gate: gate.New(), Source: f.source, Digests: intent.SHA256{}, Estimator: estimator{}, Codec: codec.Checkpoint{}})
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := service.Prepare(context.Background(), cp.PrepareCommand{Binding: f.source.value.Binding, CheckpointID: "instruction-checkpoint", OperationID: "instruction-operation", Policy: f.policy})
	if err != nil {
		t.Fatal(err)
	}
	projection, err := service.MaterializePlan(context.Background(), cp.MaterializePlanQuery{Prepared: prepared.Prepared, Binding: f.source.value.Binding})
	if err != nil {
		t.Fatal(err)
	}
	view, err := projection.Plan.View(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c := f.capture
	c.Plan = projection.Plan
	s := c.Estimate.Snapshot()
	s.Estimate.InputTokens.Value = view.Receipt.EstimatedTokens
	c.Estimate, err = ms.CaptureEstimate(c.Resolved, view.Receipt.InputHash, s.Observation, s.Estimate)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := runtime.Prepare(context.Background(), c, intent.SHA256{})
	if err != nil {
		t.Fatal("valid original instruction rejected", err)
	}
	if selected.Reference().Window.Events[0].Turn != (cb.Turn{}) || view.Items[0].Role != "developer" {
		t.Fatal("instruction invented original turn or lost developer mapping")
	}
	got := f.runtime.Infer(context.Background(), selected)
	if got.State != inference.Completed || !bytes.Equal(f.writer.body, view.ProviderJSON) {
		t.Fatalf("original instruction lost: %+v", got)
	}
}
