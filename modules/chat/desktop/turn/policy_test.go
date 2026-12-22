package turn

import (
	"fmt"
	"reflect"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
)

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
		name            string
		harnesses, size int
		profiles        []wire.ChatBrowserModelProfile
		valid           bool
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
		policy := wire.ChatModelPolicy{DefaultHarness: "harness-0", Harnesses: harnesses(test.harnesses)}
		for i := range policy.Harnesses {
			policy.Harnesses[i].Models = models(test.size)
		}
		mapped, out, err := ModelPolicy(policy, test.profiles)
		if test.valid {
			if err != nil || len(mapped.Harnesses) != test.harnesses || len(out) != len(test.profiles) || mapped.DefaultHarness != "harness-0" {
				t.Fatal(test.name, err)
			}
		} else if err == nil || err.Error() != "chat_model_selection_invalid" || out != nil {
			t.Fatal(test.name, "admitted", err)
		}
	}
}

func TestCataloguePolicyPublishesEveryMappedValue(t *testing.T) {
	effort := "effort"
	policy := wire.ChatModelPolicy{DefaultHarness: "harness", Harnesses: []wire.ChatHarnessPolicy{{Name: "harness", DefaultModel: "alias", Models: []wire.ChatConfiguredModel{{Alias: "alias", Model: "runtime", DefaultEffort: &effort}}}}}
	profiles := []wire.ChatBrowserModelProfile{{Id: "id", Executor: "executor", RuntimeModel: "runtime", ModelId: "canonical", DefaultEffort: "default", Mode: "mode",
		Efforts: []wire.ChatModelEffort{{Requested: "requested", Resolved: "resolved"}}}}
	profiles[0].Required.Model, profiles[0].Required.Mode = true, true
	gotPolicy, gotProfiles, err := CataloguePolicy(policy, profiles)
	if err != nil {
		t.Fatal(err)
	}
	wantPolicy := conversation.ModelPolicy{DefaultHarness: "harness", Harnesses: map[string]conversation.ModelHarnessPolicy{"harness": {DefaultModel: "alias", Models: map[string]conversation.ConfiguredModel{"alias": {Model: "runtime", DefaultEffort: &effort}}}}}
	wantProfiles := []conversation.BrowserModelProfile{{ID: "id", Executor: "executor", RuntimeModel: "runtime", ModelID: "canonical", DefaultEffort: "default", Mode: "mode",
		Efforts: []conversation.BrowserModelEffort{{Requested: "requested", Resolved: "resolved"}}, Required: conversation.RequiredControls{Model: true, Mode: true}}}
	if !reflect.DeepEqual(gotPolicy, wantPolicy) || !reflect.DeepEqual(gotProfiles, wantProfiles) {
		t.Fatalf("%+v %+v", gotPolicy, gotProfiles)
	}
	policy.Harnesses = nil
	if _, got, err := CataloguePolicy(policy, profiles); err == nil || err.Error() != "chat_model_selection_invalid" || got != nil {
		t.Fatal("refusal changed", got, err)
	}
}

func TestCataloguePolicySharesNoEffortWithTheWire(t *testing.T) {
	effort := "effort"
	policy := wire.ChatModelPolicy{DefaultHarness: "harness", Harnesses: []wire.ChatHarnessPolicy{{Name: "harness", DefaultModel: "alias", Models: []wire.ChatConfiguredModel{{Alias: "alias", Model: "runtime", DefaultEffort: &effort}}}}}
	profiles := []wire.ChatBrowserModelProfile{{Id: "id", Executor: "executor", RuntimeModel: "runtime", ModelId: "canonical", DefaultEffort: "default", Mode: "mode",
		Efforts: []wire.ChatModelEffort{{Requested: "requested", Resolved: "resolved"}}}}
	published, _, err := CataloguePolicy(policy, profiles)
	if err != nil {
		t.Fatal(err)
	}
	kept := published.Harnesses["harness"].Models["alias"].DefaultEffort
	effort = "changed by the host"
	if kept == nil || *kept != "effort" {
		t.Fatal("the host changed the published effort")
	}
	*kept = "changed by the reader"
	if effort != "changed by the host" {
		t.Fatal("the reader changed the host's effort")
	}
}
