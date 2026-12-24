package selftest

import (
	"context"
	"strconv"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// publication is the connector publication a request selects under.
func publication(p wire.ComputerAuthorityPublication) domain.Publication {
	return domain.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

// reserved is the selection a marker or reservation admitted.
func reserved(r desktop.Request, in wire.ComputerSelfTestStart, execution *selftestsvc.Execution) (*desktop.Outcome, error) {
	version := strconv.FormatUint(uint64(execution.Binding().Version), 10)
	return desktop.Result(&wire.ComputerSelfTestObserve{OperationId: r.OperationID, WorkspaceId: in.WorkspaceId, ComputerGeneration: in.Publication.Generation, PlanVersion: &version}, nil)
}

// markerBegin selects the operation's original durable parent and admits
// its marker once. A refused selection is refused; a store without markers
// is unavailable; a marker not admitted now is unknown, never retried.
func (a SelfTest) markerBegin(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ComputerSelfTestStart
	if !parse(r, true, "ComputerSelfTestStart", &in) {
		return desktop.InvalidRequest()
	}
	slot, err := a.Slot(ctx)
	if err != nil {
		return unavailable()
	}
	execution, err := slot.Select(ctx, in.WorkspaceId, r.OperationID, publication(in.Publication))
	if err != nil {
		return refused()
	}
	repo := slot.MarkerRepository()
	if repo == nil {
		return unavailable()
	}
	if !execution.AdmitMarker(ctx, repo) {
		return &desktop.Outcome{Status: "unknown", Code: "COMPUTER_SELFTEST_MARKER_UNKNOWN"}, nil
	}
	return reserved(r, in, execution)
}

// reserve durably reserves the original selection's start once. Only a
// retained selection with a live marker reserves; a reservation not
// admitted now is unknown, never retried.
func (a SelfTest) reserve(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
	var in wire.ComputerSelfTestStart
	if !parse(r, true, "ComputerSelfTestStart", &in) {
		return desktop.InvalidRequest()
	}
	slot, err := a.Slot(ctx)
	if err != nil {
		return unavailable()
	}
	execution, err := slot.Reserved(in.WorkspaceId, r.OperationID, publication(in.Publication))
	if err != nil || !execution.HasLiveMarker() {
		return refused()
	}
	if !execution.ReserveForStart(ctx) {
		return &desktop.Outcome{Status: "unknown", Code: "COMPUTER_SELFTEST_RESERVATION_UNKNOWN"}, nil
	}
	return reserved(r, in, execution)
}
