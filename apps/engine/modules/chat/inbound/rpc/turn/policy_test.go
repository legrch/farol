package turn

import (
	"fmt"
	"reflect"
	"testing"

	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func mappedPolicy(t *testing.T, policy wire.ChatModelPolicy, profiles []wire.ChatBrowserModelProfile) (selection.TaskPolicy, []selection.BrowserProfile, error) {
	t.Helper()
	in := &chatv1.TurnStart{}
	if err := contract(map[string]any{
		"policy":   policy,
		"profiles": profiles,
	}, in); err != nil {
		t.Fatal(err)
	}
	return modelPolicy(in.GetPolicy(), in.GetProfiles())
}

func TestChatModelPolicyBoundsItsWireArrays(t *testing.T) {
	base := chatStartInput()
	harnesses := func(n int) []wire.ChatHarnessPolicy {
		out := make([]wire.ChatHarnessPolicy, n)
		for i := range out {
			out[i] = base.Policy.Harnesses[0]
			out[i].Name = fmt.Sprintf("harness-%d", i)
		}
		return out
	}
	models := func(n int) []wire.ChatConfiguredModel {
		out := make([]wire.ChatConfiguredModel, n)
		for i := range out {
			out[i] = base.Policy.Harnesses[0].Models[0]
			out[i].Alias = fmt.Sprintf("model-%d", i)
		}
		return out
	}
	profiles := func(n int) []wire.ChatBrowserModelProfile {
		out := make([]wire.ChatBrowserModelProfile, n)
		for i := range out {
			out[i] = base.Profiles[0]
		}
		return out
	}
	efforts := func(n int) []wire.ChatBrowserModelProfile {
		out := profiles(1)
		out[0].Efforts = make([]wire.ChatModelEffort, n)
		return out
	}
	for _, test := range []struct {
		name      string
		harnesses int
		size      int
		profiles  []wire.ChatBrowserModelProfile
		valid     bool
	}{
		{"one", 1, 1, profiles(1), true},
		{"maximum", 16, 64, profiles(128), true},
		{"maximum-efforts", 1, 1, efforts(32), true},
		{"no-harness", 0, 1, profiles(1), false},
		{"harnesses", 17, 1, profiles(1), false},
		{"no-model", 1, 0, profiles(1), false},
		{"models", 1, 65, profiles(1), false},
		{"no-profile", 1, 1, nil, false},
		{"profiles", 1, 1, profiles(129), false},
		{"no-effort", 1, 1, efforts(0), false},
		{"efforts", 1, 1, efforts(33), false},
	} {
		policy := wire.ChatModelPolicy{
			DefaultHarness: "harness-0",
			Harnesses:      harnesses(test.harnesses),
		}
		for i := range policy.Harnesses {
			policy.Harnesses[i].Models = models(test.size)
		}
		mapped, out, err := mappedPolicy(t, policy, test.profiles)
		if test.valid {
			if err != nil || len(mapped.Harnesses) != test.harnesses || len(out) != len(test.profiles) || mapped.DefaultHarness != "harness-0" {
				t.Fatal(test.name, err)
			}
		} else if err == nil || err.Error() != "chat_model_selection_invalid" || out != nil {
			t.Fatal(test.name, "admitted", err)
		}
	}
}

func TestChatModelPolicyRefusesANameTwice(t *testing.T) {
	for _, twice := range []string{"harness", "model"} {
		in := startModel()
		if twice == "harness" {
			in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
		} else {
			in.Policy.Harnesses[0].Models = append(in.Policy.Harnesses[0].Models, in.Policy.Harnesses[0].Models[0])
		}
		if _, out, err := mappedPolicy(t, in.Policy, in.Profiles); err != errModelSelectionInvalid || out != nil {
			t.Fatal(twice, err)
		}
	}
}

func TestChatModelPolicyKeepsEveryMappedValue(t *testing.T) {
	effort := "effort"
	policy := wire.ChatModelPolicy{
		DefaultHarness: "harness",
		Harnesses: []wire.ChatHarnessPolicy{{
			Name:         "harness",
			DefaultModel: "alias",
			Models: []wire.ChatConfiguredModel{{
				Alias:         "alias",
				Model:         "runtime",
				DefaultEffort: &effort,
			}},
		}},
	}
	profiles := []wire.ChatBrowserModelProfile{{
		Id:            "id",
		Executor:      "executor",
		RuntimeModel:  "runtime",
		ModelId:       "canonical",
		DefaultEffort: "default",
		Mode:          "mode",
		Efforts:       []wire.ChatModelEffort{{Requested: "requested", Resolved: "resolved"}},
	}}
	profiles[0].Required.Model, profiles[0].Required.Mode = true, true
	gotPolicy, gotProfiles, err := mappedPolicy(t, policy, profiles)
	if err != nil {
		t.Fatal(err)
	}
	wantPolicy := selection.TaskPolicy{
		DefaultHarness: "harness",
		Harnesses: map[string]selection.TaskHarness{"harness": {
			DefaultModel: "alias",
			Models: map[string]selection.TaskModel{"alias": {
				Model:         "runtime",
				DefaultEffort: &effort,
			}},
		}},
	}
	wantProfiles := []selection.BrowserProfile{{
		ID:            "id",
		Executor:      "executor",
		RuntimeModel:  "runtime",
		ModelID:       "canonical",
		DefaultEffort: "default",
		Mode:          "mode",
		Efforts: []selection.BrowserEffort{{
			Requested: "requested",
			Resolved:  "resolved",
		}},
		Required: selection.RequiredControls{
			Model: true,
			Mode:  true,
		},
	}}
	if !reflect.DeepEqual(gotPolicy, wantPolicy) || !reflect.DeepEqual(gotProfiles, wantProfiles) {
		t.Fatalf("%+v %+v", gotPolicy, gotProfiles)
	}
	policy.Harnesses = nil
	if _, got, err := mappedPolicy(t, policy, profiles); err == nil || err.Error() != "chat_model_selection_invalid" || got != nil {
		t.Fatal("refusal changed", got, err)
	}
}

func TestConfigureReadOnlyAppliesAnAdmittedQuestion(t *testing.T) {
	in := &chatv1.ReadSubmit{}
	source := startModel()
	if err := contract(map[string]any{
		"policy":   source.Policy,
		"profiles": source.Profiles,
	}, in); err != nil {
		t.Fatal(err)
	}
	var cmd readsvc.SubmitPreviewCommand
	if err := ConfigureRead(in, &cmd); err != nil {
		t.Fatal(err)
	}
	policy, profiles, err := modelPolicy(in.Policy, in.Profiles)
	if err != nil || !reflect.DeepEqual(cmd.Policy, policy) || !reflect.DeepEqual(cmd.Profiles, profiles) {
		t.Fatal(cmd, err)
	}
	in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
	if err := ConfigureRead(in, &cmd); err != errModelSelectionInvalid || !reflect.DeepEqual(cmd.Policy, policy) || !reflect.DeepEqual(cmd.Profiles, profiles) {
		t.Fatal(cmd, err)
	}
}
