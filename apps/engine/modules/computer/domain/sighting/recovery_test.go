package sighting

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestRecoveredPage(t *testing.T) {
	for _, c := range []struct {
		state string
		code  string
		want  string
	}{
		{"completed", "CHATGPT_PAGE_UNREACHABLE", "authenticated"},
		{"not_authenticated", "CHATGPT_APP_SELECTION_MISSING", "signed_out"},
		{"outcome_unknown", "CHATGPT_APP_SELECTION_LOST", "outcome_unknown"},
		{"failed_before_submit", "CHATGPT_PAGE_UNREACHABLE", "unreachable"},
		{"failed_before_submit", "OTHER", "unsupported"},
		{"send_requested", "", "unsupported"},
	} {
		if seen := recovered(c.state, c.code); seen.State != c.want {
			t.Fatal(c, seen)
		}
	}
	for _, code := range []string{"CHATGPT_APP_SELECTION_MISSING", "CHATGPT_APP_SELECTION_AMBIGUOUS", "CHATGPT_APP_SELECTION_CONFLICT", "CHATGPT_APP_SELECTION_LOST", "CHATGPT_COMPOSER_DRAFT_PRESENT"} {
		if got := recovered("failed_before_submit", code); got.State != "authenticated" || got.Protocol != "chatgpt-page-app-binding-block/1" {
			t.Fatal(code, got)
		}
	}
}

func TestTheResultTimeSurvivesRedeliveryAndNewerObservations(t *testing.T) {
	const at = "2026-01-02T03:04:05.000Z"
	build := strings.Repeat("a", 64)
	d, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverObservation("completed", "", "another", build, at)(d); err == nil {
		t.Fatal("unbound proof")
	}
	change := RecoverObservation("completed", "", "persist:farol-dev-chatgpt", build, at)
	next := documentfixture.Made(t, change, d)
	if next.Text("setup.chatgpt.verified.runtimeGeneration") != "persist:farol-dev-chatgpt:"+build || next.Text("setup.chatgpt.verified.protocol") != "chatgpt-page-task-recovery/1" || next.Text("setup.chatgpt.verified.verifiedAt") != at {
		t.Fatal("lost proof")
	}
	old := next.Without("setup.chatgpt.observedAt")
	if repeated, err := RecoverObservation("outcome_unknown", "", "", "", at)(old); err != nil || repeated != old {
		t.Fatal("older file lost a verification on a tie", err)
	}
	if later := documentfixture.Made(t, RecoverObservation("not_authenticated", "", "", "", "2026-01-02T03:04:07.000Z"), next); later.At("setup.chatgpt.verified") != nil {
		t.Fatal("the later result was not saved")
	}
	if repeated, err := change(next); err != nil || repeated != next {
		t.Fatal("duplicate change", err)
	}
	for _, state := range []string{"signed_out", "outcome_unknown", "unsupported", "unreachable"} {
		live := documentfixture.Made(t, Observe(Sighting{State: state}, "2026-01-02T03:04:06.000Z", false), next)
		if older, err := change(live); err != nil || older != live {
			t.Fatal("replaced", state, err)
		}
	}
}
