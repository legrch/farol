package policy_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const savedPolicy = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"saved-model"}}}}}`

func runtimeModels() []codex.RuntimeModel {
	high := "high"
	return []codex.RuntimeModel{{ID: "a", Model: "first-model"}, {ID: "b", Model: "marked-model", Default: true, SupportedEfforts: []string{"high"}, DefaultEffort: &high}}
}

func digestOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func TestEffectiveTakesTheDefaultOnlyWithoutASavedPolicy(t *testing.T) {
	for name, config := range map[string][]byte{"nothing": nil, "null": []byte("null")} {
		got, err := modelPolicy().Effective(context.Background(), modelapp.EffectiveQuery{Config: config, Models: runtimeModels()})
		if err != nil {
			t.Fatal(name, err)
		}
		x := got.Selection
		if x.Harness != "codex" || x.ModelAlias != "default" || x.Model != "marked-model" || x.Effort == nil || *x.Effort != "high" ||
			x.ConfigSHA256 != digestOf("farol-task-default-model/1\nmarked-model\nhigh\n") || !x.Valid() {
			t.Fatal(name, x)
		}
	}
	got, err := modelPolicy().Effective(context.Background(), modelapp.EffectiveQuery{Models: []codex.RuntimeModel{{ID: "a", Model: "plain", Default: true}}})
	if err != nil || got.Selection.Effort != nil || got.Selection.ConfigSHA256 != digestOf("farol-task-default-model/1\nplain\n\n") {
		t.Fatal(got, err)
	}
}

func TestEffectiveLetsASavedPolicyDecide(t *testing.T) {
	policy := modelPolicy()
	want, err := modelapp.Models{Policy: policy}.ResolveTaskSourceModel(context.Background(), []byte(savedPolicy))
	if err != nil || want.Selection == nil {
		t.Fatal(want, err)
	}
	// The saved model is not in the list, and the list has no say.
	got, err := policy.Effective(context.Background(), modelapp.EffectiveQuery{Config: []byte(savedPolicy), Models: runtimeModels()})
	if err != nil || got.Selection != *want.Selection || got.Selection.Model != "saved-model" || got.Selection.ModelAlias != "small" {
		t.Fatal(got, err)
	}
}

func TestEffectiveRefusesAndNeverFallsBack(t *testing.T) {
	for name, query := range map[string]modelapp.EffectiveQuery{
		"invalid policy":      {Config: []byte(`{"defaultHarness":"codex"}`), Models: runtimeModels()},
		"no object":           {Config: []byte(`[`), Models: runtimeModels()},
		"unsupported harness": {Config: []byte(`{"defaultHarness":"other","harnesses":{"other":{"defaultModel":"m","models":{"m":{"model":"x"}}}}}`), Models: runtimeModels()},
		"no list":             {},
		"no default":          {Models: []codex.RuntimeModel{{ID: "a", Model: "first-model"}}},
		"odd effort":          {Models: []codex.RuntimeModel{{ID: "a", Model: "m", Default: true, DefaultEffort: new(string)}}},
	} {
		if got, err := modelPolicy().Effective(context.Background(), query); got != nil || !errors.Is(err, task.ErrAgentModel) {
			t.Error(name, got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := modelPolicy().Effective(ctx, modelapp.EffectiveQuery{Models: runtimeModels()}); got != nil || !errors.Is(err, task.ErrUnavailable) {
		t.Error("cancelled", got, err)
	}
}
