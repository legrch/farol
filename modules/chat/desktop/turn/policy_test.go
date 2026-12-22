package turn

import (
	"fmt"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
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
