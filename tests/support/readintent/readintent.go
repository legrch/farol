// Package readintent supplies the same controlled browser observations and
// selection inputs to the wire and intent integration tests.
package readintent

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

type Confirmation struct {
	Admission             intent.Receipt
	Observation           wire.BrowserAccountObservation
	ConfirmedPrincipalKey string
}

type Selection struct {
	Admission intent.Receipt
	Policy    wire.ChatModelPolicy
	Requested wire.ChatModelRequest
	Profiles  []wire.ChatBrowserModelProfile
}

type Clock struct {
	Now uint64
}

func (c *Clock) NowMillis() uint64 { return c.Now }

func Snapshot() approval.AccountObservation {
	return approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("c", 64),
		ObservedAtMillis: 1,
		ExpiresAtMillis:  100,
	}
}

func Account(a intent.Receipt) Confirmation {
	return Confirmation{
		Admission:             a,
		ConfirmedPrincipalKey: strings.Repeat("c", 64),
		Observation: wire.BrowserAccountObservation{
			State:            "observed",
			Source:           "provider-session-v1",
			PrincipalKey:     strings.Repeat("c", 64),
			ObservedAtMillis: "1",
			ExpiresAtMillis:  "100",
		},
	}
}

func Model(a intent.Receipt) Selection {
	low, standard := "low", "standard"
	return Selection{Admission: a,
		Policy: wire.ChatModelPolicy{
			DefaultHarness: "browser",
			Harnesses: []wire.ChatHarnessPolicy{{
				Name:         "browser",
				DefaultModel: "chatgpt",
				Models: []wire.ChatConfiguredModel{{
					Alias:         "chatgpt",
					Model:         "controlled-model",
					DefaultEffort: &low,
				}},
			}},
		},
		Requested: wire.ChatModelRequest{
			Effort: &low,
			Mode:   &standard,
		},
		Profiles: []wire.ChatBrowserModelProfile{{
			Id:            "configured",
			Executor:      "browser",
			RuntimeModel:  "controlled-model",
			ModelId:       "controlled-model",
			DefaultEffort: "low",
			Mode:          "standard",
			Efforts: []wire.ChatModelEffort{{
				Requested: "low",
				Resolved:  "low",
			}},
			Required: wire.BrowserRequiredControls{
				Model:  true,
				Effort: true,
				Mode:   true,
			},
		}},
	}
}
