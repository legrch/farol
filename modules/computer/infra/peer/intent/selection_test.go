package intent

import (
	"errors"
	"testing"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/contracts/conversation"
	domainselection "github.com/legrch/farol/modules/chat/domain/selection"
	"github.com/legrch/farol/modules/computer/app/port"
)

type digests struct{}

func (digests) Digest([]byte) (string, error) {
	return "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e", nil
}

func TestCatalogueMapsTheResolvedCapture(t *testing.T) {
	low, standard := "low", "standard"
	policy := chatport.ModelPolicy{DefaultHarness: "browser", Harnesses: map[string]chatport.ModelHarnessPolicy{"browser": {DefaultModel: "chatgpt", Models: map[string]chatport.ConfiguredModel{"chatgpt": {Model: "controlled-model", DefaultEffort: &low}}}}}
	profiles := []chatport.BrowserModelProfile{{ID: "configured", Executor: "browser", RuntimeModel: "controlled-model", ModelID: "controlled-model", DefaultEffort: "low", Mode: "standard", Efforts: []chatport.BrowserModelEffort{{Requested: "low", Resolved: "low"}}, Required: domainselection.RequiredControls{Model: true, Effort: true, Mode: true}}}
	catalogue, err := Catalogue(conversation.NewModelCatalogues(digests{}).Read(policy, profiles, nil))
	if err != nil {
		t.Fatal(err)
	}
	got, err := catalogue.Resolve(port.IntentRequest{Effort: &low, Mode: &standard}, "account")
	if err != nil {
		t.Fatal(err)
	}
	selected := port.IntentSelection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "controlled-model", Effort: "low", Mode: "standard"}
	want := port.IntentCapture{Selection: selected,
		Resolution: port.IntentResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: selected, ConfigSHA256: "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e", TranslationID: "configured"},
		Required:   port.IntentControls{Model: true, Effort: true, Mode: true}}
	if *got != want {
		t.Fatalf("%+v", got)
	}
	missing := "other"
	if got, err := catalogue.Resolve(port.IntentRequest{Harness: &missing}, "account"); got != nil || err == nil {
		t.Fatal(got, err)
	}
	if got, err := catalogue.Resolve(port.IntentRequest{Model: &missing}, "account"); got != nil || err == nil {
		t.Fatal(got, err)
	}
	refused := errors.New("mapping")
	if got, err := Catalogue(nil, refused); got != nil || err != refused {
		t.Fatal(got, err)
	}
}
