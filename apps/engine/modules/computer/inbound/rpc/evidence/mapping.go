package evidence

import (
	"encoding/json"

	"google.golang.org/protobuf/encoding/protojson"

	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/evidence"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/ipc"
)

// read is the publication one request body asks for, decoded by the wire's own
// shape; nothing else is a request.
func read(raw []byte) (evidencesvc.PublishReportCommand, bool) {
	var body wire.SupportExportRequest
	if ipc.ValidateJSON(raw) != nil || wire.Validate(exporting.Request, raw) != nil || json.Unmarshal(raw, &body) != nil {
		return evidencesvc.PublishReportCommand{}, false
	}
	// As a call does: the admitted values are decoded into the contract.
	admitted, err := json.Marshal(body)
	if err != nil {
		return evidencesvc.PublishReportCommand{}, false
	}
	in := &computerv1.SupportExport{}
	if protojson.Unmarshal(admitted, in) != nil {
		return evidencesvc.PublishReportCommand{}, false
	}
	cmd, err := command(in)
	return cmd, err == nil
}

// command is the publication in asks for. A name that no writer of the log has
// asks for none.
func command(in *computerv1.SupportExport) (evidencesvc.PublishReportCommand, error) {
	if !audit.Writer(in.GetWriter()) {
		return evidencesvc.PublishReportCommand{}, errWriter
	}
	b := in.GetBuild()
	out := evidencesvc.PublishReportCommand{
		Target: in.GetTarget(),
		Writer: in.GetWriter(),
		Facts: evidence.Facts{GeneratedAt: in.GetGeneratedAt(),
			Build: evidence.Build{
				Schema:           b.GetSchema(),
				Product:          b.GetProduct(),
				Version:          b.GetVersion(),
				BundleID:         b.GetBundleId(),
				UpdateChannel:    b.GetUpdateChannel(),
				BuildVersion:     b.BuildVersion,
				BuiltAt:          b.GetBuiltAt(),
				SourceCommit:     b.GetSourceCommit(),
				SourceTreeDigest: b.GetSourceTreeDigest(),
				SourceDirty:      b.GetSourceDirty(),
				BuildID:          b.GetBuildId(),
			},
			Runtime: evidence.Runtime{
				State:    in.GetRuntimeState(),
				Identity: in.RuntimeIdentity,
			},
			Capabilities: evidence.Capabilities{
				NativeFilesystem: in.GetNativeFilesystem(),
				NativeAgent:      in.GetNativeAgent(),
				LiveProvider:     in.GetLiveProvider(),
			},
			Embedded: evidence.Embedded{
				Node:     in.GetNode(),
				Electron: in.Electron,
				Chrome:   in.Chrome,
			},
			Tasks: evidence.Tasks{
				Total:   in.GetTasksTotal(),
				Running: in.GetTasksRunning(),
				Waiting: in.GetTasksWaiting(),
				Failed:  in.GetTasksFailed(),
			}},
		Counters: audit.Counters{
			UnmappedCodes:              int64(in.GetUnmappedCodes()),
			RejectedMetadata:           int64(in.GetRejectedMetadata()),
			WriteFailures:              int64(in.GetWriteFailures()),
			DroppedEntries:             int64(in.GetDroppedEntries()),
			UnrecordedUncertainEntries: int64(in.GetUnrecordedUncertainEntries()),
		},
	}
	for _, rejection := range in.GetRecentRejections() {
		taken := audit.Rejection{
			Kind:   rejection.GetKind(),
			Issues: []audit.Issue{},
		}
		for _, issue := range rejection.GetIssues() {
			taken.Issues = append(taken.Issues, audit.Issue{
				Path: issue.GetPath(),
				Code: issue.GetCode(),
			})
		}
		out.Counters.RecentRejections = append(out.Counters.RecentRejections, taken)
	}
	for _, lifecycle := range in.GetActiveLifecycles() {
		out.Active = append(out.Active, lifecycle.GetId())
	}
	out.Facts.OSVersion, out.Facts.EngineSHA256 = in.OsVersion, in.EngineSha256
	if t := in.GetTunnel(); t != nil {
		out.Facts.Tunnel = &evidence.Tunnel{
			Current:    t.GetCurrent(),
			Running:    t.Running,
			WasRunning: t.WasRunning,
			Unresolved: t.GetUnresolved(),
			Exited:     t.Exited,
			ExitCode:   t.ExitCode,
			Signal:     t.Signal,
		}
	}
	for _, e := range in.GetEnds() {
		out.Facts.Ends = append(out.Facts.Ends, evidence.End{
			At:       e.GetAt(),
			Source:   e.GetSource(),
			Phase:    e.GetPhase(),
			Event:    e.GetEvent(),
			Code:     e.GetCode(),
			State:    e.GetState(),
			ExitCode: e.ExitCode,
			Signal:   e.Signal,
			Forced:   e.GetForced(),
		})
	}
	return out, nil
}
