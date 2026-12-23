package container

import (
	"context"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
)

func readAccountInput(a computerpeer.IntentReceipt) readAccountConfirmation {
	return readAccountConfirmation{Admission: a, ConfirmedPrincipalKey: strings.Repeat("c", 64), Observation: wire.BrowserAccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: "1", ExpiresAtMillis: "100"}}
}
func approveReadAccountFixture(t *testing.T, computer *ComputerIngress, a computerpeer.IntentReceipt) *readApproved {
	t.Helper()
	computer.setAccountClock(&accountSendClock{now: 1})
	receipt, err := computer.approveReadAccount(context.Background(), "explicit-account", readAccountInput(a))
	if err != nil || receipt == nil {
		t.Fatal("explicit account approval", receipt, err)
	}
	return receipt
}

func TestReadIntentAccountExplicitApprovalIsRequiredAndRetained(t *testing.T) {
	f, computer, a := readIntentUnapprovedFixture(t)
	ctx := context.Background()
	before, claims := len(f.journal.entries), computer.claims().Len()
	if h, err := computer.promoteRead(ctx, "without-confirmation", readIntentPromotion(a)); err == nil || h != nil || len(f.journal.entries) != before || computer.claims().Len() != claims {
		t.Fatal("observation-free intent promoted without approval", h, err)
	} else if out, mapped := readAccountOutcome(err); mapped != nil || out.Status != "refused" || out.Code != "read_intent_account_not_approved" {
		t.Fatal("missing approval is not a known refusal", out, mapped)
	}
	r := approveReadAccountFixture(t, computer, a)
	if r.Admission != a || r.ApprovalId == "" || r.PrincipalKey != readAccountInput(a).ConfirmedPrincipalKey || len(f.journal.entries) != before || f.physical.sends != 0 {
		t.Fatal("approval changed owner, journal or browser", r)
	}
	claims = computer.claims().Len()
	want := *r
	r.ApprovalId = "caller-mutated"
	for _, operation := range []string{"explicit-account", "duplicate-confirmation"} {
		got, err := computer.approveReadAccount(ctx, operation, readAccountInput(a))
		if err != nil || got == nil || *got != want || computer.claims().Len() != claims {
			t.Fatal("exact replay did not retain original private grant", got, err)
		}
	}
	changed := readAccountInput(a)
	changed.Observation.ObservedAtMillis = "2"
	if _, err := computer.approveReadAccount(ctx, "refresh-by-replay", changed); err == nil || computer.claims().Len() != claims {
		t.Fatal("approval silently refreshed", err)
	}
	resolveReadSelectionFixture(t, computer, a)
	if _, err := computer.promoteRead(ctx, "promote-confirmed", readIntentPromotion(a)); err != nil {
		t.Fatal(err)
	}
}

func TestReadIntentAccountRefusesInvalidOrStaleConfirmationBeforeGrant(t *testing.T) {
	for _, variant := range []string{"principal-mismatch", "owner", "session", "task", "turn", "participant", "operation", "store-revision", "stale", "future", "expired", "unsafe-time", "withdrawn", "authority-withdrawn", "cancelled"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a := readIntentUnapprovedFixture(t)
			clock := &accountSendClock{now: 1}
			computer.setAccountClock(clock)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			in := readAccountInput(a)
			switch variant {
			case "principal-mismatch":
				in.ConfirmedPrincipalKey = strings.Repeat("d", 64)
			case "owner":
				in.Admission.OwnerID = "other"
			case "session":
				in.Admission.SessionID = "other"
			case "task":
				in.Admission.TaskID = "other"
			case "turn":
				in.Admission.TurnID = "other"
			case "participant":
				in.Admission.ParticipantID = "other"
			case "operation":
				in.Admission.OperationID = "other"
			case "store-revision":
				in.Admission.StoreRevision = "999"
			case "stale":
				clock.now = 5002
				in.Observation.ExpiresAtMillis = "10000"
			case "future":
				in.Observation.ObservedAtMillis = "2"
			case "expired":
				clock.now = 100
			case "unsafe-time":
				in.Observation.ExpiresAtMillis = "9007199254740992"
			case "withdrawn":
				if _, err := computer.withdrawRead(ctx, "discard", readWithdrawal{Admission: a}); err != nil {
					t.Fatal(err)
				}
			case "authority-withdrawn":
				if _, err := computer.Deactivate(ctx, "withdraw-authority"); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			before := len(f.journal.entries)
			if r, err := computer.approveReadAccount(ctx, "owner-confirmation", in); err == nil || r != nil {
				t.Fatal("invalid confirmation accepted", r, err)
			}
			c, err := computer.capturedRead(a)
			if err != nil || c.Account() != nil || len(f.journal.entries) != before || f.physical.sends != 0 {
				t.Fatal("refusal retained authority or performed effect", err)
			}
		})
	}
}

func TestReadIntentAccountRevokeBlocksQueuedSendAndCannotBeReapproved(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	c, _ := computer.capturedRead(a)
	receipt := *c.Approved()
	h, err := computer.promoteRead(ctx, "queued-send", readIntentPromotion(a))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.ingress.Facade().PrepareNext(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	request := readRevocation{Admission: a, ApprovalId: receipt.ApprovalID}
	wrong := request
	wrong.ApprovalId = "copied-unowned"
	if _, err = computer.revokeReadAccount(ctx, "wrong-revoke", wrong); err == nil {
		t.Fatal("wrong approval selected")
	}
	before := len(f.journal.entries)
	result, err := computer.revokeReadAccount(ctx, "explicit-revoke", request)
	if err != nil || result == nil || result.Admission != a || len(f.journal.entries) != before {
		t.Fatal("revoke", result, err)
	}
	claims := computer.claims().Len()
	again, err := computer.revokeReadAccount(ctx, "duplicate-revoke", request)
	if err != nil || !reflect.DeepEqual(result, again) || computer.claims().Len() != claims {
		t.Fatal("revoke replay", again, err)
	}
	if _, err = computer.approveReadAccount(ctx, "replace-revoked", readAccountInput(a)); err == nil {
		t.Fatal("revoked intent approved again")
	}
	actual, _ := f.ingress.Get(h.HandleId)
	if err = actual.Conversation.Send(ctx, 10000); err != nil || f.physical.sends != 0 {
		t.Fatal("revoked grant sent", err)
	}
	terminal, err := actual.Conversation.Result(ctx)
	if err != nil || terminal.Code != "SEND_NOT_SENT" {
		t.Fatal("refusal lost", terminal, err)
	}
}

func readAccountAdmitted(t *testing.T) (*chatComputerFixture, *ComputerIngress, computerpeer.IntentReceipt) {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, _, _, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	computer.setAccountClock(&accountSendClock{now: 1})
	if _, err := NewChatComputerIngress(f.ingress, computer); err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(context.Background(), "read-admission", readIntentAdmission{Publication: computer.receipt(), SessionId: "session", TaskId: "wire-task", TurnId: "wire-turn", WorkspaceIds: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	return f, computer, *a
}

func TestReadIntentAccountApprovalAndRevoke(t *testing.T) {
	f, computer, a := readAccountAdmitted(t)
	r, err := computer.approveReadAccount(context.Background(), "account", readAccountInput(a))
	if err != nil || r.Admission != a || r.PrincipalKey != readAccountInput(a).ConfirmedPrincipalKey {
		t.Fatal("approval crossed", r, err)
	}
	v, err := computer.revokeReadAccount(context.Background(), "revoke", readRevocation{Admission: a, ApprovalId: r.ApprovalId})
	if err != nil || v.Admission != a || f.physical.sends != 0 {
		t.Fatal("revoke", v, err)
	}
}

type readAccountHookClock struct{ hook func() }

func (c readAccountHookClock) NowMillis() uint64 { c.hook(); return 1 }

func TestReadIntentAccountClassifiesKnownRefusalWithoutGrant(t *testing.T) {
	ctx := context.Background()
	for _, variant := range []string{"stale", "expired", "principal", "revoke-id"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a := readAccountAdmitted(t)
			input := readAccountInput(a)
			code := "CHAT_ACCOUNT_APPROVAL_STALE"
			switch variant {
			case "stale":
				computer.setAccountClock(&accountSendClock{now: 5002})
				input.Observation.ExpiresAtMillis = "10000"
			case "expired":
				computer.setAccountClock(&accountSendClock{now: 100})
			case "principal":
				input.ConfirmedPrincipalKey = strings.Repeat("d", 64)
				code = "read_intent_account_invalid"
			case "revoke-id":
				_ = approveReadAccountFixture(t, computer, a)
				code = "read_intent_account_not_owned"
			}
			before := len(f.journal.entries)
			var err error
			if variant == "revoke-id" {
				_, err = computer.revokeReadAccount(ctx, "known-refusal", readRevocation{Admission: a, ApprovalId: "other-approval"})
			} else {
				_, err = computer.approveReadAccount(ctx, "known-refusal", input)
			}
			if out, mapped := readAccountOutcome(err); mapped != nil || out.Status != "refused" || out.Code != code {
				t.Fatal("known refusal lost", out, mapped)
			}
			c, err := computer.capturedRead(a)
			if err != nil || (variant != "revoke-id" && c.Account() != nil) || (variant == "revoke-id" && c.Revoked()) || len(f.journal.entries) != before || f.physical.sends != 0 {
				t.Fatal("refusal changed grant/journal or sent", err)
			}
			if (variant == "stale" || variant == "expired") && computer.claims().State("known-refusal") == fence.Absent {
				t.Fatal("refused policy call must retain consumed operation claim")
			}
		})
	}
}

func TestReadIntentAccountKeepsLateGrantOutcomeUnknown(t *testing.T) {
	f, computer, a := readAccountAdmitted(t)
	c, err := computer.capturedRead(a)
	if err != nil {
		t.Fatal(err)
	}
	computer.setAccountClock(readAccountHookClock{hook: func() { _, _ = computer.rootState().Withdraw() }})
	got, err := computer.approveReadAccount(context.Background(), "late-withdrawal", readAccountInput(a))
	if out, mapped := readAccountOutcome(err); got != nil || mapped == nil || out != nil {
		t.Fatal("late grant outcome upgraded", got, out, mapped)
	}
	if c.Account() == nil || c.Approved() != nil || !computer.rootState().Unknown() || f.physical.sends != 0 {
		t.Fatal("late grant was not fenced")
	}
	if _, err = computer.approveReadAccount(context.Background(), "replacement", readAccountInput(a)); err == nil {
		t.Fatal("poisoned account admission retried")
	}
}
