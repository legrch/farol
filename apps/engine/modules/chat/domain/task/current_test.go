package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestTheHeldTaskIsComparedWithTheFactsOfNow(t *testing.T) {
	sendable := Verdict{
		Stands:      true,
		Confirmable: true,
	}
	for _, row := range []struct {
		name   string
		change func(*Facts)
		read   Verdict
		attach Verdict
	}{
		{"unchanged", func(*Facts) {}, sendable, sendable},
		{"settings unread", func(f *Facts) { f.Settings = nil },
			Verdict{Code: "SETTINGS_UNAVAILABLE"}, Verdict{Code: "SETTINGS_UNAVAILABLE"}},
		// The copies of an attachment task wait for the review.
		{"review", func(f *Facts) { f.Settings.ReviewRequired = true },
			Verdict{
				Code:   "CHATGPT_TASK_REQUIRES_REVIEW",
				Drop:   true,
				Stands: true,
			},
			Verdict{
				Code:   "CHATGPT_TASK_REQUIRES_REVIEW",
				Stands: true,
			}},
		{"another account", func(f *Facts) { f.Settings.Account = "other" },
			Verdict{
				Code: "CHATGPT_CONNECTION_NOT_VERIFIED",
				Drop: true,
			},
			Verdict{
				Code: "CHATGPT_CONNECTION_NOT_VERIFIED",
				Drop: true,
			}},
		{"new generation", func(f *Facts) { f.Settings.Generation, f.Settings.VerifiedGeneration = "4", "4" },
			Verdict{
				Code: "WORKSPACE_VERIFICATION_REQUIRED",
				Drop: true,
			}, sendable},
		{"another workspace verified", func(f *Facts) { f.Settings.Verified = "other" },
			Verdict{
				Code:   "WORKSPACE_VERIFICATION_REQUIRED",
				Drop:   true,
				Stands: true,
			}, sendable},
		{"verified by another build", func(f *Facts) { f.Settings.AccountBuild = "old" },
			Verdict{Stands: true}, Verdict{Stands: true}},
	} {
		facts := ready()
		row.change(&facts)
		for kind, want := range map[operation.Kind]Verdict{
			operation.Readonly:   row.read,
			operation.Attachment: row.attach,
		} {
			held := Task{
				kind: kind,
				origin: Origin{
					Workspace:  "w",
					Account:    "digest",
					Generation: "3",
				},
				until: made.Add(Lifetime),
			}
			if got := held.Current(facts, made); got != want {
				t.Error(row.name, kind, got)
			}
		}
	}
}

func TestExpiryComesBeforeEveryOtherReason(t *testing.T) {
	for kind, code := range map[operation.Kind]string{
		operation.Readonly:   "CHATGPT_TASK_PREVIEW_EXPIRED",
		operation.Attachment: "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
	} {
		held := Task{
			kind:  kind,
			until: made,
		}
		if got := held.Current(Facts{}, made); got != (Verdict{
			Code: code,
			Drop: true,
		}) {
			t.Error(kind, got)
		}
	}
}
