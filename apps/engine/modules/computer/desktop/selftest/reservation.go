package selftest

import (
	"context"
	"strconv"

	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// publication is the connector publication a request selects under.
func publication(p wire.ComputerAuthorityPublication) domain.Publication {
	return domain.Publication{Fence: p.Fence, StoreRevision: p.StoreRevision, SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest, PublishOperationID: p.PublishOperationId}
}

// reserved is the selection a marker or reservation admitted.
func reserved(r envelope.Request, in wire.ComputerSelfTestStart, execution *selftestsvc.Execution) (*envelope.Outcome, error) {
	version := strconv.FormatUint(uint64(execution.Binding().Version), 10)
	return envelope.Result(&wire.ComputerSelfTestObserve{OperationId: r.OperationID, WorkspaceId: in.WorkspaceId, ComputerGeneration: in.Publication.Generation, PlanVersion: &version}, nil)
}

// markerBegin selects the operation's original durable parent and admits
// its marker once. A refused selection is refused; a store without markers
// is unavailable; a marker not admitted now is unknown, never retried.
func (a SelfTest) markerBegin(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ComputerSelfTestStart
	if !parse(r, true, "ComputerSelfTestStart", &in) {
		return envelope.InvalidRequest()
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
		return &envelope.Outcome{Status: "unknown", Code: "COMPUTER_SELFTEST_MARKER_UNKNOWN"}, nil
	}
	return reserved(r, in, execution)
}

// reserve durably reserves the original selection's start once. Only a
// retained selection with a live marker reserves; a reservation not
// admitted now is unknown, never retried.
func (a SelfTest) reserve(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ComputerSelfTestStart
	if !parse(r, true, "ComputerSelfTestStart", &in) {
		return envelope.InvalidRequest()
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
		return &envelope.Outcome{Status: "unknown", Code: "COMPUTER_SELFTEST_RESERVATION_UNKNOWN"}, nil
	}
	return reserved(r, in, execution)
}
