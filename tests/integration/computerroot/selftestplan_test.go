package computerroot_test

import (
	"context"
	"testing"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/inbound/desktop/connector"
)

// selfTestPlanFor is the self-test service's plan owner over the connector
// slot, as newConnectorSelfTest selects it, whose Create already opened run.
func selfTestPlanFor(s *computerConnector, slot *connectordesktop.Slot, workspace string, ids selftestsvc.IDs, run *selfTestRunLease) selftestsvc.PlanOwner {
	var publication = slot.Publication()
	return selftestsvc.PlanOwnerFixture{IDs: ids, Workspace: workspace, Run: run, Steps: connectorSelfTestSteps(s, slot, publication)}.Owner(s.mutations().selftest)
}

func TestSelfTestPlanRefusesMissingConnectorBeforeScratch(t *testing.T) {
	connector, _, journal, _ := selfTestFileFixture(t)
	ids := selftestsvc.IDs{Run: "00000000-0000-4000-8000-000000000002", Write: "write", WriteCall: "write-call", Edit: "edit", EditCall: "edit-call", Quick: "quick", QuickCall: "quick-call", QuickCancel: "quick-cancel", Cancel: "cancel", CancelCall: "cancel-call", CancelOperation: "cancel-op"}
	plan := selftestsvc.PlanOwnerFixture{IDs: ids, Workspace: "work", Steps: connectorSelfTestSteps(connector, nil, connectordomain.Publication{})}.Owner(connector.mutations().selftest)
	out := plan.Create(context.Background())
	if out.Status != "unknown" || selftestsvc.PlanOwnerRun(plan) != nil || journal.admits != 0 {
		t.Fatal("missing slot admitted scratch", out)
	}
}
