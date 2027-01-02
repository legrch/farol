package browser

import (
	"context"
	"strings"
	"sync"
	"testing"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

// Real pure approval and adapter, injected exchange only: no boot/live approval.
func TestObservedAccountReachesIndependentApprovalAndExactSend(t *testing.T) {
	approved := approval.AccountObservation{
		State:            "observed",
		Source:           "provider-session-v1",
		PrincipalKey:     strings.Repeat("c", 64),
		ObservedAtMillis: 10,
		ExpiresAtMillis:  60000,
	}
	for _, variant := range []string{"matching", "changed", "omitted"} {
		t.Run(variant, func(t *testing.T) {
			a, e, clock := adapterFixture(t)
			scope := account.Scope{
				ProfileID:         "profile",
				BackendGeneration: "backend",
				OwnerID:           "owner",
				SessionID:         "session",
			}
			owner, err := approvalcap.New(scope, &sync.Mutex{}, clock)
			if err != nil {
				t.Fatal(err)
			}
			grant, err := owner.Approve(context.Background(), capabilityport.ApproveParams{
				ApprovalID:       "explicit-approval",
				ExpectedRevision: 0,
				Observation:      approved,
			})
			if err != nil {
				t.Fatal(err)
			}
			snapshot := approval.AccountObservation{
				State:            "observed",
				Source:           "provider-session-v1",
				PrincipalKey:     strings.Repeat("c", 64),
				ObservedAtMillis: 10,
				ExpiresAtMillis:  60000,
			}
			if variant == "changed" {
				snapshot.PrincipalKey = strings.Repeat("d", 64)
			}
			if variant == "omitted" {
				snapshot = approval.AccountObservation{}
			}
			e.hook = func(ctx context.Context, command browser.Command) (browser.Reply, error) {
				if r, ok := command.(browser.VerifySendCommand); ok {
					return browser.VerifiedReply{Verification: browser.SendVerification{
						Account:            snapshot,
						Binding:            r.Binding,
						Pinned:             r.Requested,
						Required:           r.Required,
						Observed:           exchangeFacts(r.Requested),
						PreviousUserTurnID: r.PreviousUserTurnID,
						PreviousReplyID:    r.PreviousReplyID,
						IntentDigest:       r.IntentDigest,
						EvidenceID:         "proof-operation",
					}}, nil
				}
				r, ok := command.(browser.SendCommand)
				if !ok {
					t.Fatal("unexpected command")
				}
				if r.Verification.Account != snapshot {
					t.Fatal("account changed before Send")
				}
				return browser.SentReply{
					Binding:        r.Binding,
					VerificationID: r.Verification.EvidenceID,
					Status:         "submitted",
				}, nil
			}
			proof, err := a.VerifySend(verifyFixture())
			if err != nil {
				t.Fatal(err)
			}
			inspected := false
			err = grant.WithCurrent(context.Background(), capabilityport.WithCurrentParams{
				Scope:       scope,
				ApprovalID:  "explicit-approval",
				Observation: proof.Account,
			}, func(v account.Approval) error {
				inspected = true
				if v.PrincipalKey != approved.PrincipalKey {
					t.Fatal("configured account became authority")
				}
				return nil
			})
			if variant != "matching" {
				if err == nil || inspected || len(e.calls) != 1 {
					t.Fatal("missing or changed account authorized")
				}
				return
			}
			if err != nil || !inspected {
				t.Fatal("mapped snapshot lost approval", err)
			}
			request := sendFixture()
			request.Verification = *proof
			if _, err := a.Send(request); err != nil {
				t.Fatal(err)
			}
			if len(e.calls) != 2 {
				t.Fatal("unexpected dispatch count")
			}
		})
	}
}
