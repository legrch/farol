package handoff

import (
	"context"

	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var looking = invocation.Call[wire.TaskHandoffStatusRequest, *taskv1.HandoffStatus]{
	Response: "TaskHandoffStatus",
	Ended:    ended[wire.TaskHandoffStatusRequest],
}

// Status looks where a task stands.
func (s *Server) Status(ctx context.Context, in *taskv1.HandoffStatusRequest) (*taskv1.HandoffStatus, error) {
	found, err := s.tasks.ReadHandoffStatus(budgetcap.Ending(ctx, invocation.Ending(ctx)), handoffsvc.ReadHandoffStatusCommand{
		TaskID:          in.GetTaskId(),
		IncludeEvidence: in.GetIncludeEvidence(),
	})
	if err != nil {
		return nil, err
	}
	return status(found), nil
}

func status(r *handoffsvc.ReadHandoffStatusResult) *taskv1.HandoffStatus {
	return &taskv1.HandoffStatus{
		Row:             row(r.Row),
		Reference:       reference(r.Reference),
		Capabilities:    capabilities(r.Capabilities),
		MayNeedApproval: r.MayNeedApproval,
		Observed:        r.Observed,
		Evidence:        evidence(r.Evidence),
		EvidenceState:   optional(string(r.EvidenceState)),
	}
}

// evidence is what Codex reported of an ended turn, nil when none was read. An
// exit code is given only where one was stored.
func evidence(e *task.TurnEvidence) *taskv1.HandoffEvidence {
	if e == nil {
		return nil
	}
	out := &taskv1.HandoffEvidence{
		CommandCount:          uint32(e.CommandCount),
		UnnamedPathCount:      uint32(e.UnnamedPathCount),
		FileChangeCount:       uint32(e.FileChangeCount),
		FailedFileChangeCount: uint32(e.FailedFileChangeCount),
		OtherCount:            uint32(e.OtherCount),
	}
	for _, command := range e.ReportedCommands {
		reported := &taskv1.HandoffReportedCommand{}
		if command.HasExitCode {
			code := uint32(command.ReportedExitCode)
			reported.ReportedExitCode = &code
		}
		out.ReportedCommands = append(out.ReportedCommands, reported)
	}
	for _, path := range e.ReportedPaths {
		out.ReportedPaths = append(out.ReportedPaths, &taskv1.HandoffReportedPath{Path: text(path)})
	}
	for _, gap := range e.Gaps {
		out.Gaps = append(out.Gaps, &taskv1.HandoffGap{Kind: string(gap)})
	}
	return out
}
