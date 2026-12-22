package conversation

import (
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	modelselection "github.com/legrch/farol/modules/chat/app/services/selection"
	domainselection "github.com/legrch/farol/modules/chat/domain/selection"
)

type digesterFixture struct{ inputs int }

func (d *digesterFixture) Digest([]byte) (string, error) {
	d.inputs++
	return "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e", nil
}

func TestModelCatalogueResolvesTheMappedConfiguration(t *testing.T) {
	low, standard := "low", "standard"
	policy := ModelPolicy{DefaultHarness: "browser", Harnesses: map[string]ModelHarnessPolicy{"browser": {DefaultModel: "chatgpt", Models: map[string]ConfiguredModel{"chatgpt": {Model: "controlled-model", DefaultEffort: &low}}}}}
	profiles := []BrowserModelProfile{{ID: "configured", Executor: "browser", RuntimeModel: "controlled-model", ModelID: "controlled-model", DefaultEffort: "low", Mode: "standard", Efforts: []BrowserModelEffort{{Requested: "low", Resolved: "low"}}, Required: RequiredControls{Model: true, Effort: true, Mode: true}}}
	digests := &digesterFixture{}
	catalogue, err := NewModelCatalogues(digests).Read(policy, profiles, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := catalogue.Resolve(ModelRequest{Effort: &low, RequestedMode: &standard}, "account")
	if err != nil || digests.inputs != 1 {
		t.Fatal(got, err)
	}
	selection := Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "controlled-model", Effort: "low", Mode: "standard"}
	want := ModelCapture{Selection: selection,
		Resolution: ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: selection, ConfigSHA256: "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e", TranslationID: "configured"},
		Required:   RequiredControls{Model: true, Effort: true, Mode: true}}
	if *got != want {
		t.Fatalf("%+v", got)
	}
	harness, model := "other", "other"
	for name, c := range map[string]struct {
		request ModelRequest
		code    modelselection.Code
	}{
		"harness": {ModelRequest{Harness: &harness}, modelselection.HarnessMissing},
		"model":   {ModelRequest{Model: &model}, modelselection.ModelMissing},
	} {
		if got, err := catalogue.Resolve(c.request, "account"); got != nil || err == nil || err.Error() != string(c.code) {
			t.Fatal(name, got, err)
		}
	}
}

func TestModelCatalogueKeepsTheMappingRefusal(t *testing.T) {
	refused := errors.New("mapping")
	if got, err := NewModelCatalogues(&digesterFixture{}).Read(ModelPolicy{}, nil, refused); got != nil || !errors.Is(err, refused) {
		t.Fatal(got, err)
	}
	var missing *ModelCatalogue
	if got, err := missing.Resolve(ModelRequest{}, "account"); got != nil || err == nil {
		t.Fatal(got, err)
	}
}

func TestModelCatalogueKeepsItsOwnCopyOfEveryMappedValue(t *testing.T) {
	effort := "effort"
	policy := ModelPolicy{DefaultHarness: "harness", Harnesses: map[string]ModelHarnessPolicy{"name": {DefaultModel: "model", Models: map[string]ConfiguredModel{"alias": {Model: "runtime", DefaultEffort: &effort}}}}}
	profiles := []BrowserModelProfile{{ID: "id", Executor: "executor", RuntimeModel: "runtime", ModelID: "canonical", DefaultEffort: "default", Mode: "mode",
		Efforts: []BrowserModelEffort{{Requested: "requested", Resolved: "resolved"}}, Required: RequiredControls{Model: true, Mode: true}}}
	catalogue, err := NewModelCatalogues(&digesterFixture{}).Read(policy, profiles, nil)
	if err != nil {
		t.Fatal(err)
	}
	held := "effort"
	wantPolicy := client.ModelPolicy{DefaultHarness: "harness", Harnesses: map[string]client.ModelHarnessPolicy{"name": {DefaultModel: "model", Models: map[string]client.ConfiguredModel{"alias": {Model: "runtime", DefaultEffort: &held}}}}}
	wantProfiles := []client.BrowserModelProfile{{ID: "id", Executor: "executor", RuntimeModel: "runtime", ModelID: "canonical", DefaultEffort: "default", Mode: "mode",
		Efforts: []client.BrowserModelEffort{{Requested: "requested", Resolved: "resolved"}}, Required: domainselection.RequiredControls{Model: true, Mode: true}}}
	effort = "changed"
	profiles[0].Efforts[0].Requested = "changed"
	profiles[0].ID = "changed"
	policy.Harnesses["name"].Models["alias"] = ConfiguredModel{Model: "changed"}
	policy.Harnesses["other"] = ModelHarnessPolicy{}
	if !reflect.DeepEqual(catalogue.policy, wantPolicy) || !reflect.DeepEqual(catalogue.profiles, wantProfiles) {
		t.Fatalf("catalogue follows the caller: %+v %+v", catalogue.policy, catalogue.profiles)
	}
	empty, err := NewModelCatalogues(&digesterFixture{}).Read(ModelPolicy{}, nil, nil)
	if err != nil || empty.policy.Harnesses != nil || empty.profiles != nil {
		t.Fatal("absent collections became present", empty, err)
	}
}
