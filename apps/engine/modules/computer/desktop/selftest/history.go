package selftest

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// selection is the wire selection of one listed self-test binding.
func selection(b mutation.SelfTestBinding) wire.ComputerSelfTestObserve {
	version := strconv.FormatUint(uint64(b.Version), 10)
	return wire.ComputerSelfTestObserve{OperationId: b.Identity.OperationID, WorkspaceId: b.WorkspaceID, ComputerGeneration: envelope.Decimal(b.ComputerGeneration), PlanVersion: &version}
}

// markerHistory lists the workspace's self-test markers. A missing slot, a
// refused listing or a result outside the wire schema is unavailable.
func (a SelfTest) markerHistory(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ComputerSelfTestHistoryRequest
	if !parse(r, false, "ComputerSelfTestHistoryRequest", &in) {
		return envelope.InvalidRequest()
	}
	slot, err := a.Slot(ctx)
	if err != nil {
		return unavailable()
	}
	entries, err := slot.Markers(ctx, in.WorkspaceId)
	if err != nil {
		return unavailable()
	}
	result := &wire.ComputerSelfTestMarkerHistory{WorkspaceId: in.WorkspaceId, Entries: make([]wire.ComputerSelfTestMarkerEntry, 0, len(entries))}
	for _, entry := range entries {
		result.Entries = append(result.Entries, wire.ComputerSelfTestMarkerEntry{Selection: selection(entry.Binding), Phase: string(entry.Phase)})
	}
	if envelope.ValidateValue("ComputerSelfTestMarkerHistory", result) != nil {
		return unavailable()
	}
	return envelope.Result(result, nil)
}

// history lists the workspace's durable self-test parents, under the same
// refusals as markerHistory.
func (a SelfTest) history(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var in wire.ComputerSelfTestHistoryRequest
	if !parse(r, false, "ComputerSelfTestHistoryRequest", &in) {
		return envelope.InvalidRequest()
	}
	slot, err := a.Slot(ctx)
	if err != nil {
		return unavailable()
	}
	entries, err := slot.History(ctx, in.WorkspaceId)
	if err != nil {
		return unavailable()
	}
	result := &wire.ComputerSelfTestHistory{WorkspaceId: in.WorkspaceId, Entries: make([]wire.ComputerSelfTestHistoryEntry, 0, len(entries))}
	for _, entry := range entries {
		result.Entries = append(result.Entries, wire.ComputerSelfTestHistoryEntry{Selection: selection(entry.Binding), Phase: string(entry.Phase)})
	}
	if envelope.ValidateValue("ComputerSelfTestHistory", result) != nil {
		return unavailable()
	}
	return envelope.Result(result, nil)
}
