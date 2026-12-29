package check

import "testing"

func TestPageCodes(t *testing.T) {
	for _, row := range []struct{ code, explicit, app string }{
		{"CHATGPT_SIGN_IN_REQUIRED", "CHATGPT_SIGN_IN_REQUIRED", "CHATGPT_SIGN_IN_REQUIRED"},
		{"CHATGPT_PAGE_UNREACHABLE", "CHATGPT_ROUTE_UNAVAILABLE", "CHATGPT_ROUTE_UNAVAILABLE"},
		{"CHATGPT_TASK_IN_PROGRESS", "CHATGPT_TASK_IN_PROGRESS", "CHATGPT_TASK_IN_PROGRESS"},
		{"CHATGPT_COMPOSER_DRAFT_PRESENT", "CHATGPT_COMPOSER_DRAFT_PRESENT", "CHATGPT_COMPOSER_DRAFT_PRESENT"},
		{"CHATGPT_COMPOSER_UNAVAILABLE", "CHATGPT_COMPOSER_UNAVAILABLE", "CHATGPT_COMPOSER_UNAVAILABLE"},
		{"CHATGPT_UI_UNRECOGNIZED", "CHATGPT_UI_UNRECOGNIZED", "CHATGPT_UI_UNRECOGNIZED"},
		{"CHATGPT_APP_SELECTION_MISSING", "CHATGPT_APP_SELECTION_MISSING", "CHATGPT_APP_SELECTION_MISSING"},
		{"CHATGPT_APP_SELECTION_AMBIGUOUS", "CHATGPT_APP_SELECTION_AMBIGUOUS", "CHATGPT_APP_SELECTION_AMBIGUOUS"},
		{"CHATGPT_APP_SELECTION_CONFLICT", "CHATGPT_APP_SELECTION_CONFLICT", "CHATGPT_APP_SELECTION_CONFLICT"},
		{"CHATGPT_APP_SELECTION_LOST", "CHATGPT_APP_SELECTION_LOST", "CHATGPT_APP_SELECTION_LOST"},
		{"CHATGPT_TEMPORARY_CHAT_REQUIRED", "CONNECTION_CHECK_PREREQUISITES_REQUIRED", "CHATGPT_TEMPORARY_CHAT_REQUIRED"},
		{"CHATGPT_INSTANT_MODEL_REQUIRED", "CONNECTION_CHECK_PREREQUISITES_REQUIRED", "CHATGPT_INSTANT_MODEL_REQUIRED"},
		{"CHATGPT_SUBMIT_UNAVAILABLE", "CONNECTION_CHECK_PREREQUISITES_REQUIRED", "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED"},
		{"", "CONNECTION_CHECK_PREREQUISITES_REQUIRED", "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED"},
		{"constructor", "CONNECTION_CHECK_PREREQUISITES_REQUIRED", "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED"},
	} {
		for _, state := range []string{"not_authenticated", "failed_before_submit"} {
			page := Page{State: state, Code: row.code}
			if got := DecideAttempt(page, false); got.Outcome != Refused || got.Code != row.explicit {
				t.Error(state, row, got)
			}
			if got := DecideVerification(page, "none", false, Withdrawal{}); got.Outcome != Refused || got.Code != row.app || got.Clear {
				t.Error(state, row, got)
			}
		}
	}
}

func TestOutcomes(t *testing.T) {
	if Observe != "observe" || Verified != "verified" || Refused != "refused" || Unknown != "unknown" {
		t.Fatal(Observe, Verified, Refused, Unknown)
	}
}

func TestDecideJournal(t *testing.T) {
	unknown := Decision{Outcome: Unknown, Code: "CONNECTION_CHECK_OUTCOME_UNKNOWN"}
	verified := Decision{Outcome: Verified}
	observe := Decision{Outcome: Observe}
	for _, row := range []struct {
		name    string
		journal Journal
		want    Decision
	}{
		{"unknown journal", Journal{Phase: "outcome_unknown"}, unknown},
		{"settling receipt", Journal{Phase: "verified", Receipt: true, Settling: true}, observe},
		{"missing record", Journal{Phase: "verified", Receipt: true}, unknown},
		{"missing proof", Journal{Phase: "verified", Attachment: "recorded"}, unknown},
		{"exact proof", Journal{Phase: "verified", Receipt: true, Attachment: "recorded"}, verified},
		{"unverified", Journal{Phase: "verified", Receipt: true, Attachment: "unverified"}, verified},
		{"changed", Journal{Phase: "verified", Receipt: true, Attachment: "changed"}, unknown},
		{"unsaved", Journal{Phase: "verified", Receipt: true, Attachment: "unsaved"}, Decision{Outcome: Unknown, Code: "SETTINGS_WRITE_FAILED"}},
		{"replayed unsaved", Journal{Phase: "verified", Receipt: true, Attachment: "unsaved", Replay: true}, verified},
		{"replay", Journal{Phase: "verified", Receipt: true, Replay: true}, verified},
		{"unfinished replay", Journal{Phase: "verified", Receipt: true, Replay: true, Settling: true}, unknown},
		{"refused replay", Journal{Phase: "refused_before_send", Replay: true}, Decision{Outcome: Refused, Code: "CONNECTION_CHECK_BLOCKED"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := DecideJournal(row.journal); got != row.want {
				t.Fatalf("got %+v, want %+v", got, row.want)
			}
		})
	}
}

func TestDecideAttempt(t *testing.T) {
	before := Page{State: "failed_before_submit", Code: "CHATGPT_PAGE_UNREACHABLE"}
	acknowledged := before
	acknowledged.Acknowledged = true
	unknown := Decision{Outcome: Unknown, Code: "CONNECTION_CHECK_OUTCOME_UNKNOWN"}
	observe := Decision{Outcome: Observe}
	for _, row := range []struct {
		name     string
		page     Page
		dispatch bool
		want     Decision
	}{
		{"document draft", Page{State: "document", Code: "CHATGPT_COMPOSER_DRAFT_PRESENT"}, false, Decision{Outcome: Refused, Code: "CHATGPT_COMPOSER_DRAFT_PRESENT"}},
		{"document model", Page{State: "document", Code: "CHATGPT_INSTANT_MODEL_REQUIRED"}, false, Decision{Outcome: Refused, Code: "CHATGPT_INSTANT_MODEL_REQUIRED"}},
		{"document blocked", Page{State: "document", Code: "CONNECTION_CHECK_BLOCKED"}, false, Decision{Outcome: Refused, Code: "CONNECTION_CHECK_BLOCKED"}},
		{"capture failed", Page{State: "document"}, false, Decision{Outcome: Refused, Code: "CONNECTION_CHECK_PREREQUISITES_REQUIRED"}},
		{"throw", Page{State: "threw"}, false, unknown},
		{"unarmed uncertain", Page{State: "outcome_unknown"}, false, unknown},
		{"intent despite refusal", before, true, observe},
		{"ack despite refusal", acknowledged, false, unknown},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := DecideAttempt(row.page, row.dispatch); got != row.want {
				t.Fatalf("got %+v, want %+v", got, row.want)
			}
		})
	}
}

func TestDecideVerification(t *testing.T) {
	before := Page{State: "failed_before_submit", Code: "CHATGPT_PAGE_UNREACHABLE"}
	acknowledged := before
	acknowledged.Acknowledged = true
	refused := Decision{Outcome: Refused, Code: "CHATGPT_ROUTE_UNAVAILABLE", Inspect: true}
	clear := refused
	clear.Clear = true
	observe := Decision{Outcome: Observe}
	lost := Decision{Outcome: Unknown, Code: "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"}
	for _, row := range []struct {
		name       string
		page       Page
		claim      string
		ownMark    bool
		withdrawal Withdrawal
		want       Decision
	}{
		{"preflight signed out", Page{State: "preflight", SignedOut: true}, "none", false, Withdrawal{}, Decision{Outcome: Refused, Code: "CHATGPT_SIGN_IN_REQUIRED"}},
		{"preflight route", Page{State: "preflight"}, "none", false, Withdrawal{}, Decision{Outcome: Refused, Code: "CHATGPT_ROUTE_UNAVAILABLE"}},
		{"preflight binding", Page{State: "preflight", Stage: "binding-invalidated", SignedOut: true}, "none", false, Withdrawal{}, Decision{Outcome: Refused, Code: "CONNECTOR_APP_VERIFICATION_NOT_READY"}},
		{"original mark", before, "done", true, Withdrawal{}, clear},
		{"separate mark", before, "done", false, Withdrawal{}, refused},
		{"claim refused", before, "refused", false, Withdrawal{}, refused},
		{"lost claim", before, "unknown", true, Withdrawal{}, lost},
		{"lost clear", before, "done", true, Withdrawal{Failed: true}, lost},
		{"lost settings question", before, "none", false, Withdrawal{Failed: true}, lost},
		{"moved", before, "none", false, Withdrawal{Changed: true}, Decision{Outcome: Refused, Code: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"}},
		{"uncertain page", Page{State: "outcome_unknown"}, "done", true, Withdrawal{}, observe},
		{"dispatch followed by refusal", Page{State: "failed_before_submit", Dispatched: true}, "done", true, Withdrawal{}, observe},
		{"unclaimed dispatch followed by refusal", Page{State: "failed_before_submit", Dispatched: true}, "none", false, Withdrawal{}, lost},
		{"acknowledged", acknowledged, "done", true, Withdrawal{}, observe},
		{"receipt", Page{State: "receipt_confirmed"}, "done", false, Withdrawal{}, observe},
		{"no claim", Page{State: "completed"}, "none", false, Withdrawal{}, Decision{Outcome: Refused, Code: "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE"}},
		{"unclaimed unknown", Page{State: "outcome_unknown"}, "none", false, Withdrawal{}, lost},
		{"unclaimed click", acknowledged, "none", false, Withdrawal{}, lost},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := DecideVerification(row.page, row.claim, row.ownMark, row.withdrawal); got != row.want {
				t.Fatalf("got %+v, want %+v", got, row.want)
			}
		})
	}
}
