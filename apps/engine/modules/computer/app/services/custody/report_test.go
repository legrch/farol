package custody

import (
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"testing"
)

func TestReportMayOnlyWithdrawTheOriginalUnsentClaimOnce(t *testing.T) {
	for _, row := range []struct {
		name, attempt, claim, state   string
		separate, acknowledged, clear bool
	}{
		{"first", "first", "done", "failed_before_submit", false, false, true},
		{"not authenticated", "first", "done", "not_authenticated", false, false, true},
		{"separate", "first", "done", "failed_before_submit", true, false, false},
		{"different attempt", "second", "done", "failed_before_submit", false, false, false},
		{"no claim", "", "none", "failed_before_submit", false, false, false},
		{"lost claim", "first", "unknown", "failed_before_submit", false, false, false},
		{"lost page", "first", "done", "outcome_unknown", false, false, false},
		{"acknowledged", "first", "done", "failed_before_submit", false, true, false},
		{"observed", "first", "done", "receipt_confirmed", false, false, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			s, f := service(t)
			cmd := ClaimCommand{Scope: asked(), Attempt: "first"}
			if row.separate {
				f.document = f.document.With("connectors.secureMcp.appVerificationPending", true).With("setup.connect.outcomeUnknown", true)

				cmd.Separate = separateOf(cmd.Scope)
			}
			want(t, claim(t, s, cmd), Done, "")
			f.calls = nil
			report := ReportCommand{Scope: asked(), Attempt: row.attempt, Claim: row.claim, Page: check.Page{State: row.state, Acknowledged: row.acknowledged}}
			reply, err := s.Report(t.Context(), report)
			if err != nil {
				t.Fatal(err)
			}
			if (len(f.calls) > 0) != row.clear || reply.Withdrawn != row.clear {
				t.Fatal(row, reply.Code, f.calls)
			}
			f.calls = nil
			report.Page = check.Page{State: "failed_before_submit"}
			if _, err := s.Report(t.Context(), report); err != nil || len(f.calls) > 0 {
				t.Fatal("second withdrawal", err, f.calls)
			}
		})
	}
}
