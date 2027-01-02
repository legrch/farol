package policy_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

func TestEffectiveWithoutACapability(t *testing.T) {
	if _, err := (*policycap.Capability)(nil).Effective(context.Background(), capabilityport.EffectiveParams{
		Config: nil,
		Models: runtimeModels(),
	}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
}

const savedPolicy = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"saved-model"}}}}}`

func runtimeModels() []codex.RuntimeModel {
	high := "high"
	return []codex.RuntimeModel{{
		ID:    "a",
		Model: "first-model",
	}, {
		ID:               "b",
		Model:            "marked-model",
		Default:          true,
		SupportedEfforts: []string{"high"},
		DefaultEffort:    &high,
	}}
}

func digestOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func TestEffectiveTakesTheDefaultOnlyWithoutASavedPolicy(t *testing.T) {
	for name, config := range map[string][]byte{
		"nothing": nil,
		"null":    []byte("null"),
	} {
		got, err := modelPolicy().Effective(context.Background(), capabilityport.EffectiveParams{
			Config: config,
			Models: runtimeModels(),
		})
		if err != nil {
			t.Fatal(name, err)
		}
		x := got
		if x.Harness != "codex" || x.ModelAlias != "default" || x.Model != "marked-model" || x.Effort == nil || *x.Effort != "high" ||
			x.ConfigSHA256 != digestOf("farol-task-default-model/1\nmarked-model\nhigh\n") || !x.Valid() {
			t.Fatal(name, x)
		}
	}
	got, err := modelPolicy().Effective(context.Background(), capabilityport.EffectiveParams{
		Config: nil,
		Models: []codex.RuntimeModel{{ID: "a", Model: "plain", Default: true}},
	})
	if err != nil || got.Effort != nil || got.ConfigSHA256 != digestOf("farol-task-default-model/1\nplain\n\n") {
		t.Fatal(got, err)
	}
}

func TestEffectiveLetsASavedPolicyDecide(t *testing.T) {
	rules := modelPolicy()
	want, err := rules.ResolveTaskSourceModel(context.Background(), []byte(savedPolicy))
	if err != nil || want.Selection == nil {
		t.Fatal(want, err)
	}
	// The saved model is not in the list, and the list has no say.
	got, err := rules.Effective(context.Background(), capabilityport.EffectiveParams{
		Config: []byte(savedPolicy),
		Models: runtimeModels(),
	})
	if err != nil || !reflect.DeepEqual(got, *want.Selection) || got.Model != "saved-model" || got.ModelAlias != "small" {
		t.Fatal(got, err)
	}
}

func TestEffectiveRefusesAndNeverFallsBack(t *testing.T) {
	for name, query := range map[string]struct {
		Config []byte
		Models []codex.RuntimeModel
	}{
		"invalid policy": {Config: []byte(`{"defaultHarness":"codex"}`), Models: runtimeModels()},
		"no object":      {Config: []byte(`[`), Models: runtimeModels()},
		"unsupported harness": {
			Config: []byte(`{"defaultHarness":"other","harnesses":{"other":{"defaultModel":"m","models":{"m":{"model":"x"}}}}}`),
			Models: runtimeModels(),
		},
		"no list":    {},
		"no default": {Models: []codex.RuntimeModel{{ID: "a", Model: "first-model"}}},
		"odd effort": {Models: []codex.RuntimeModel{{
			ID:            "a",
			Model:         "m",
			Default:       true,
			DefaultEffort: new(string),
		}}},
	} {
		if got, err := modelPolicy().Effective(context.Background(), capabilityport.EffectiveParams{
			Config: query.Config,
			Models: query.Models,
		}); got != (source.Selection{}) || !errors.Is(err, domain.ErrAgentModel) {
			t.Error(name, got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := modelPolicy().Effective(ctx, capabilityport.EffectiveParams{
		Config: nil,
		Models: runtimeModels(),
	}); got != (source.Selection{}) || !errors.Is(err, domain.ErrUnavailable) {
		t.Error("cancelled", got, err)
	}
}
