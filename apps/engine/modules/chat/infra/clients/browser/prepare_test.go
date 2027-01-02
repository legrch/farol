package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func TestVerificationAndPreparationRejectCrossedEvidence(t *testing.T) {
	for _, fault := range []string{"account", "effort", "mode", "connector", "grant", "digest", "user", "reply", "document", "evidence"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd browser.Command) (browser.Reply, error) {
				r := cmd.(browser.VerifySendCommand)
				v := browser.SendVerification{
					Binding:            r.Binding,
					Pinned:             r.Requested,
					Required:           r.Required,
					Observed:           exchangeFacts(r.Requested),
					PreviousUserTurnID: r.PreviousUserTurnID,
					PreviousReplyID:    r.PreviousReplyID,
					IntentDigest:       r.IntentDigest,
					EvidenceID:         "proof",
				}
				switch fault {
				case "account":
					v.Pinned.AccountID = "other"
				case "effort":
					v.Observed.Effort.Value = "high"
				case "mode":
					v.Observed.Mode.Value = "pro"
				case "connector":
					v.Observed.Connector.Value = "other"
				case "grant":
					v.Pinned.ConnectorGrantID = "other"
				case "digest":
					v.IntentDigest = strings.Repeat("b", 64)
				case "user":
					v.PreviousUserTurnID = "other"
				case "reply":
					v.PreviousReplyID = "other"
				case "document":
					v.Binding.Document.DocumentGeneration++
				case "evidence":
					v.EvidenceID = ""
				}
				return browser.VerifiedReply{Verification: v}, nil
			}
			if result, err := a.VerifySend(verifyFixture()); result != nil || err != Unsettled || len(e.calls) != 1 {
				t.Fatal("crossed verification accepted")
			}
		})
	}
	for _, fault := range []string{"saved", "cid", "lease", "readiness", "code"} {
		t.Run(fault, func(t *testing.T) {
			a, e, _ := adapterFixture(t)
			e.hook = func(_ context.Context, cmd browser.Command) (browser.Reply, error) {
				r := cmd.(browser.PrepareCommand)
				b := bindingFixture()
				b.Reservation = r.Lease
				reply := browser.PreparedReply{
					Saved:     true,
					Readiness: "ready",
					Binding:   b,
				}
				switch fault {
				case "saved":
					reply.Saved = false
				case "cid":
					reply.Binding.Document.ConversationID = "other"
				case "lease":
					reply.Binding.Reservation.Generation++
				case "readiness":
					reply.Readiness = "guessed"
				case "code":
					reply.Code = "unclassified error"
				}
				return reply, nil
			}
			r := browser.PrepareCommand{
				Lease: leaseFixture(),
				Target: conversation.Target{
					Required: selection.RequiredControls{
						Model:     true,
						Effort:    true,
						Mode:      true,
						Connector: true,
					},
					Mode:               conversation.OwnedSaved,
					ConversationID:     "conversation",
					PreviousUserTurnID: "u",
					PreviousReplyID:    "r",
					Selection:          selectionFixture(),
				},
				DeadlineMillis: deadline,
			}
			if result, err := a.Prepare(r); result != nil || err != Unsettled {
				t.Fatal("crossed preparation accepted")
			}
		})
	}
}
