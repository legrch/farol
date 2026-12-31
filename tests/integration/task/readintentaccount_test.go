package task_test

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/tests/support/readintent"
)

func approveReadAccountFixture(t *testing.T, computer *ComputerIngress, a intent.Receipt) *readApproved {
	t.Helper()
	computer.setAccountClock(&readintent.Clock{Now: 1})
	receipt, err := computer.approveReadAccount(context.Background(), "explicit-account", readintent.Account(a))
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
	if r.Admission != a || r.ApprovalId == "" || r.PrincipalKey != readintent.Account(a).ConfirmedPrincipalKey || len(f.journal.entries) != before || f.physical.sends != 0 {
		t.Fatal("approval changed owner, journal or browser", r)
	}
	claims = computer.claims().Len()
	want := *r
	r.ApprovalId = "caller-mutated"
	for _, operation := range []string{"explicit-account", "duplicate-confirmation"} {
		got, err := computer.approveReadAccount(ctx, operation, readintent.Account(a))
		if err != nil || got == nil || *got != want || computer.claims().Len() != claims {
			t.Fatal("exact replay did not retain original private grant", got, err)
		}
	}
	changed := readintent.Account(a)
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
			clock := &readintent.Clock{Now: 1}
			computer.setAccountClock(clock)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			in := readintent.Account(a)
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
				clock.Now = 5002
				in.Observation.ExpiresAtMillis = "10000"
			case "future":
				in.Observation.ObservedAtMillis = "2"
			case "expired":
				clock.Now = 100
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
			if len(f.journal.entries) != before || f.physical.sends != 0 {
				t.Fatal("refusal performed an effect")
			}
			clock.Now = 1
			r, err := computer.approveReadAccount(context.Background(), "approval-after-refusal", readintent.Account(a))
			if variant == "withdrawn" || variant == "authority-withdrawn" {
				if err == nil || r != nil {
					t.Fatal("withdrawn preview was approved", r, err)
				}
			} else if err != nil || r == nil || r.Admission != a {
				t.Fatal("refusal left the preview unapprovable", r, err)
			}
		})
	}
}

func readAccountAdmitted(t *testing.T) (*chatComputerFixture, *ComputerIngress, intent.Receipt) {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, _, _, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	computer.setAccountClock(&readintent.Clock{Now: 1})
	if err := shareChat(f.ingress, computer); err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(context.Background(), "read-admission", readIntentAdmission{Publication: computer.receipt(), SessionId: "session", TaskId: "wire-task", TurnId: "wire-turn", WorkspaceIds: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	return f, computer, *a
}

func TestReadIntentAccountApproval(t *testing.T) {
	f, computer, a := readAccountAdmitted(t)
	r, err := computer.approveReadAccount(context.Background(), "account", readintent.Account(a))
	if err != nil || r.Admission != a || r.PrincipalKey != readintent.Account(a).ConfirmedPrincipalKey {
		t.Fatal("approval crossed", r, err)
	}
	if f.physical.sends != 0 {
		t.Fatal("an approval sent")
	}
}

type readAccountHookClock struct{ hook func() }

func (c readAccountHookClock) NowMillis() uint64 { c.hook(); return 1 }

func TestReadIntentAccountClassifiesKnownRefusalWithoutGrant(t *testing.T) {
	ctx := context.Background()
	for _, variant := range []string{"stale", "expired", "principal"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a := readAccountAdmitted(t)
			input := readintent.Account(a)
			code := "CHAT_ACCOUNT_APPROVAL_STALE"
			switch variant {
			case "stale":
				computer.setAccountClock(&readintent.Clock{Now: 5002})
				input.Observation.ExpiresAtMillis = "10000"
			case "expired":
				computer.setAccountClock(&readintent.Clock{Now: 100})
			case "principal":
				input.ConfirmedPrincipalKey = strings.Repeat("d", 64)
				code = "read_intent_account_invalid"
			}
			before := len(f.journal.entries)
			var err error
			_, err = computer.approveReadAccount(ctx, "known-refusal", input)
			if out, mapped := readAccountOutcome(err); mapped != nil || out.Status != "refused" || out.Code != code {
				t.Fatal("known refusal lost", out, mapped)
			}
			if len(f.journal.entries) != before || f.physical.sends != 0 {
				t.Fatal("refusal changed the journal or sent")
			}
			if (variant == "stale" || variant == "expired") && computer.claims().State("known-refusal") == fence.Absent {
				t.Fatal("refused policy call must retain consumed operation claim")
			}
			computer.setAccountClock(&readintent.Clock{Now: 1})
			if r, err := computer.approveReadAccount(ctx, "approval-after-refusal", readintent.Account(a)); err != nil || r == nil || r.Admission != a {
				t.Fatal("refusal left the preview unapprovable", r, err)
			}
		})
	}
}

func TestReadIntentAccountKeepsLateGrantOutcomeUnknown(t *testing.T) {
	f, computer, a := readAccountAdmitted(t)
	computer.setAccountClock(readAccountHookClock{hook: func() { _, _ = computer.rootState().Withdraw() }})
	got, err := computer.approveReadAccount(context.Background(), "late-withdrawal", readintent.Account(a))
	if out, mapped := readAccountOutcome(err); got != nil || mapped == nil || out != nil {
		t.Fatal("late grant outcome upgraded", got, out, mapped)
	}
	if !computer.rootState().Unknown() || f.physical.sends != 0 {
		t.Fatal("late grant was not fenced")
	}
	if _, err := computer.approveReadAccount(context.Background(), "replacement", readintent.Account(a)); err == nil {
		t.Fatal("poisoned account admission retried")
	}
}
