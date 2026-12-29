package check_test

import (
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"testing"
)

func TestReportUsesTheDurableDispatch(t *testing.T) {
	for _, armed := range []bool{false, true} {
		owner, store, _ := preparedCheck(t)
		if armed {
			if _, err := owner.Arm(t.Context(), checkID); err != nil {
				t.Fatal(err)
			}
		}
		result, err := service.Report(t.Context(), owner, checkID, check.Page{State: "failed_before_submit"})
		if err != nil {
			t.Fatal(err)
		}
		if armed && (result.Decision.Outcome != check.Observe || string(store.entry().Phase) == "refused_before_send") {
			t.Fatal(result)
		}
		if !armed && (result.Decision.Outcome != check.Refused || string(store.entry().Phase) != "refused_before_send") {
			t.Fatal(result)
		}
	}
}
