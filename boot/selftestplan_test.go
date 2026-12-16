package boot

import (
	"context"
	"errors"
	"testing"

	mutationsvc "github.com/legrch/farol/modules/computer/app/services/mutation"
	selftestsvc "github.com/legrch/farol/modules/computer/app/services/selftest"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
)

func TestSelfTestUnsettledErrorNeverBecomesRefusal(t *testing.T) {
	err := &mutationsvc.Unsettled{Cause: &mutationct.Failure{Code: "AUTHORITY_PATH_DENIED", Retry: "never"}}
	if out := selfTestFailure("write", "op", err); out.Status != "unknown" || out.Operation != "op" {
		t.Fatal("unsettled classified as refusal", out)
	}
	if out := selfTestFailure("write", "op", errors.New("lost result")); out.Status != "unknown" {
		t.Fatal("unclassified error promoted", out)
	}
}

func TestSelfTestPlanRefusesMissingConnectorBeforeScratch(t *testing.T) {
	connector, _, journal, _ := selfTestFileFixture(t)
	plan := &connectorSelfTestPlan{connector: connector, workspace: "work", ids: selftestsvc.IDs{Run: "00000000-0000-4000-8000-000000000002", Write: "write", WriteCall: "write-call", Edit: "edit", EditCall: "edit-call", Quick: "quick", QuickCall: "quick-call", QuickCancel: "quick-cancel", Cancel: "cancel", CancelCall: "cancel-call", CancelOperation: "cancel-op"}}
	out := plan.Create(context.Background())
	if out.Status != "unknown" || plan.run != nil || journal.admits != 0 {
		t.Fatal("missing slot admitted scratch", out)
	}
}
