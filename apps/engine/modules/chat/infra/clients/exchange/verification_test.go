package exchange

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func pinnedVerification() browser.SendVerification {
	return browser.SendVerification{
		Account: approval.AccountObservation{
			State:            "observed",
			Source:           "provider-session-v1",
			PrincipalKey:     strings.Repeat("c", 64),
			ObservedAtMillis: 15,
			ExpiresAtMillis:  16,
		},
		Pinned: pinnedSelection("pinned"),
		Required: selection.RequiredControls{
			Model: true,
			Mode:  true,
		},
		Binding: pinnedBinding(),
		Observed: selection.Facts{
			Model: selection.ControlFact{
				Source:  "public-control",
				Value:   "model-value",
				Literal: "model-literal",
			},
			Effort: selection.ControlFact{
				Value:   "effort-value",
				Literal: "effort-literal",
			},
			Mode: selection.ControlFact{
				Source:  "unknown",
				Value:   "mode-value",
				Literal: "mode-literal",
			},
			Connector: selection.ControlFact{
				Source:  "public-control",
				Value:   "connector-value",
				Literal: "connector-literal",
			},
			ObservedAtMillis: 17,
		},
		PreviousUserTurnID: "previous-user",
		PreviousReplyID:    "previous-reply",
		IntentDigest:       strings.Repeat("a", 64),
		EvidenceID:         "evidence",
	}
}

// Exercises both mailbox directions using the shared external snapshot bytes.
// No pipe, browser, provider or admission is involved at this pure layer.
func TestBrowserExchangeAccountSnapshotRoundTrip(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/desktop/browser-account-observation.json")
	if err != nil {
		t.Fatal(err)
	}
	var account wire.BrowserAccountObservation
	if err := json.Unmarshal(raw, &account); err != nil {
		t.Fatal(err)
	}
	for _, present := range []bool{true, false} {
		t.Run(map[bool]string{
			true:  "observed",
			false: "unqualified",
		}[present], func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			verify := browser.VerifySendCommand{
				Binding:        command.Binding,
				Requested:      command.Verification.Pinned,
				Required:       command.Verification.Required,
				IntentDigest:   command.IntentDigest,
				DeadlineMillis: command.DeadlineMillis,
			}
			done := beginBrowserCall(b, context.Background(), verify)
			call := nextBrowserCall(t, b)
			if call.Kind != "verify-send" {
				t.Fatal("wrong command")
			}
			proof := toVerification(command.Verification)
			if present {
				copy := account
				proof.Account = &copy
			}
			encoded, err := json.Marshal(wire.BrowserVerified{Verification: proof})
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Complete(clientport.CompleteParams{
				ID:   call.ID,
				Kind: call.Kind,
				Body: encoded,
			}); err != nil {
				t.Fatal(err)
			}
			result := awaitBrowserCall(t, done)
			if result.err != nil {
				t.Fatal(result.err)
			}
			returned, ok := result.reply.(browser.VerifiedReply)
			if !ok {
				t.Fatal("wrong reply")
			}
			want := approval.AccountObservation{}
			if present {
				want = approval.AccountObservation{
					State:            "observed",
					Source:           "provider-session-v1",
					PrincipalKey:     strings.Repeat("c", 64),
					ObservedAtMillis: 1000,
					ExpiresAtMillis:  60000,
				}
			}
			if returned.Verification.Account != want {
				t.Fatal("inbound account lost or fabricated from pinned account")
			}
			command.Verification = returned.Verification
			done = beginBrowserCall(b, context.Background(), command)
			call = nextBrowserCall(t, b)
			var sent wire.BrowserSend
			if err := json.Unmarshal(call.Body, &sent); err != nil {
				t.Fatal(err)
			}
			if present {
				if sent.Verification.Account == nil || *sent.Verification.Account != account {
					t.Fatal("outbound account changed")
				}
			} else if sent.Verification.Account != nil {
				t.Fatal("omitted account fabricated")
			}
			encoded, err = json.Marshal(wire.BrowserSent{
				Binding:        sent.Binding,
				VerificationId: sent.Verification.EvidenceId,
				Status:         "submitted",
				Code:           "",
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Complete(clientport.CompleteParams{
				ID:   call.ID,
				Kind: call.Kind,
				Body: encoded,
			}); err != nil {
				t.Fatal(err)
			}
			if result := awaitBrowserCall(t, done); result.err != nil {
				t.Fatal(result.err)
			}
		})
	}
}

const pinnedVerificationJSON = `{"binding":` + pinnedBindingJSON + `,"observed":{"model":{"source":"public-control","value":"model-value","literal":"model-literal"},"effort":{"source":"unknown","value":"effort-value","literal":"effort-literal"},"mode":{"source":"unknown","value":"mode-value","literal":"mode-literal"},"connector":{"source":"public-control","value":"connector-value","literal":"connector-literal"},"observedAtMillis":"17"},"previousUserTurnId":"previous-user","previousReplyId":"previous-reply","intentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","evidenceId":"evidence","required":{"model":true,"effort":false,"mode":true,"connector":false},"pinned":{"provider":"pinned-provider","alias":"pinned-alias","accountId":"pinned-account","modelId":"pinned-model","effort":"pinned-effort","mode":"pinned-mode","connectorId":"pinned-connector","connectorGrantId":"pinned-grant","toolsEnabled":true},"account":{"state":"observed","source":"provider-session-v1","principalKey":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","observedAtMillis":"15","expiresAtMillis":"16"}}`
