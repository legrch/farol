package container

import (
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Real selection policy and original lifecycle owner; journal, native Computer
// and browser boundaries remain injected. No runtime/provider proof is implied.
func readSelectionInput(a computerpeer.IntentReceipt) readSelection {
	low, standard := "low", "standard"
	return readSelection{Admission: a,
		Policy:    wire.ChatModelPolicy{DefaultHarness: "browser", Harnesses: []wire.ChatHarnessPolicy{{Name: "browser", DefaultModel: "chatgpt", Models: []wire.ChatConfiguredModel{{Alias: "chatgpt", Model: "controlled-model", DefaultEffort: &low}}}}},
		Requested: wire.ChatModelRequest{Effort: &low, Mode: &standard},
		Profiles:  []wire.ChatBrowserModelProfile{{Id: "configured", Executor: "browser", RuntimeModel: "controlled-model", ModelId: "controlled-model", DefaultEffort: "low", Mode: "standard", Efforts: []wire.ChatModelEffort{{Requested: "low", Resolved: "low"}}, Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true}}},
	}
}
