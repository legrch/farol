// Package evidence is the desktop's door to the support report. One command
// carries the file the owner chose and what only the desktop knows; the log and
// the settings are read from their owners here. It answers the file's name,
// size and digest, and no part of the report or of a path.
package evidence

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	audit "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	settings "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	log "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/evidence"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Log reads the operations log from its owner.
type Log struct{ Service *audit.Service }

// Retained is the retained log under labels, without writer's stored counts.
func (l Log) Retained(ctx context.Context, writer string, labels []log.Label) (repo.AuditRead, error) {
	result, err := l.Service.Retained(ctx, audit.RetainedQuery{Writer: writer, Labels: labels})
	if err != nil {
		return repo.AuditRead{}, err
	}
	return result.Read, nil
}

// Document is what the settings owner answers of its document.
type Document interface {
	Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error)
}

// Settings reads the settings document from its owner.
type Settings struct{ Owner Document }

// Shown is the document as it now stands, or why there is none.
func (s Settings) Shown(ctx context.Context) (*document.Object, string, error) {
	shown, err := s.Owner.Snapshot(ctx, settings.SnapshotQuery{})
	if err != nil {
		return nil, "", err
	}
	return shown.Document, shown.Error, nil
}

var (
	_ peer.EvidenceLog      = Log{}
	_ peer.EvidenceSettings = Settings{}
)

// Publisher writes one report.
type Publisher interface {
	Publish(context.Context, service.PublishCommand) (*service.PublishResult, error)
}

// codeUnknown answers a command about which nothing can be said: the file may
// be there.
const codeUnknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN"

// Methods serves the command to the desktop's own pipe. claim consumes its
// operation ID before anything is read, and a repeated one writes nothing.
func Methods(publisher Publisher, claim func(string) error) map[string]envelope.Method {
	return map[string]envelope.Method{"computer.support.export": {Concurrent: true,
		Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			cmd, ok := Read(request.Body)
			if request.OperationID == "" || !ok {
				return envelope.InvalidRequest()
			}
			switch err := claim(request.OperationID); {
			case errors.Is(err, fence.ErrReused):
				// Nothing is known here about what that operation did.
				return &envelope.Outcome{Status: "unknown", Code: codeUnknown}, nil
			case err != nil:
				return envelope.InvalidRequest()
			}
			return publish(ctx, publisher, cmd)
		}}}
}

// Read is the publication one request body asks for, decoded by the wire's own
// shape; nothing else is a request.
func Read(raw []byte) (service.PublishCommand, bool) {
	var body wire.SupportExportRequest
	if envelope.DecodeBody(envelope.Request{Body: raw}, "SupportExportRequest", &body) != nil || !log.Writer(body.Writer) {
		return service.PublishCommand{}, false
	}
	return command(body), true
}

func publish(ctx context.Context, publisher Publisher, cmd service.PublishCommand) (*envelope.Outcome, error) {
	result, err := publisher.Publish(ctx, cmd)
	if err != nil {
		// A refused failure keeps its code; any other leaves the file unknown.
		if failure.Of(err) == failure.Refused {
			return envelope.Result(nil, err)
		}
		return &envelope.Outcome{Status: "unknown", Code: codeUnknown}, nil
	}
	return envelope.ShapedResult("SupportExportResponse",
		wire.SupportExportResponse{FileName: result.FileName, Bytes: result.Bytes, Sha256: result.SHA256}, nil)
}

func command(body wire.SupportExportRequest) service.PublishCommand {
	b := body.Build
	out := service.PublishCommand{Target: body.Target, Writer: body.Writer,
		Facts: evidence.Facts{GeneratedAt: body.GeneratedAt,
			Build: evidence.Build{Schema: b.Schema, Product: b.Product, Version: b.Version, BundleID: b.BundleId,
				UpdateChannel: b.UpdateChannel, BuildVersion: b.BuildVersion, BuiltAt: b.BuiltAt, SourceCommit: b.SourceCommit,
				SourceTreeDigest: b.SourceTreeDigest, SourceDirty: b.SourceDirty, BuildID: b.BuildId},
			Runtime: evidence.Runtime{State: body.RuntimeState, Identity: body.RuntimeIdentity},
			Capabilities: evidence.Capabilities{NativeFilesystem: body.NativeFilesystem, NativeAgent: body.NativeAgent,
				LiveProvider: body.LiveProvider},
			Embedded: evidence.Embedded{Node: body.Node, Electron: body.Electron, Chrome: body.Chrome},
			Tasks: evidence.Tasks{Total: body.TasksTotal, Running: body.TasksRunning, Waiting: body.TasksWaiting,
				Failed: body.TasksFailed}},
		Counters: log.Counters{UnmappedCodes: int64(body.UnmappedCodes), RejectedMetadata: int64(body.RejectedMetadata),
			WriteFailures: int64(body.WriteFailures), DroppedEntries: int64(body.DroppedEntries),
			UnrecordedUncertainEntries: int64(body.UnrecordedUncertainEntries)}}
	for _, rejection := range body.RecentRejections {
		taken := log.Rejection{Kind: rejection.Kind, Issues: []log.Issue{}}
		for _, issue := range rejection.Issues {
			taken.Issues = append(taken.Issues, log.Issue{Path: issue.Path, Code: issue.Code})
		}
		out.Counters.RecentRejections = append(out.Counters.RecentRejections, taken)
	}
	for _, lifecycle := range body.ActiveLifecycles {
		out.Active = append(out.Active, lifecycle.Id)
	}
	out.Facts.OSVersion, out.Facts.EngineSHA256 = body.OsVersion, body.EngineSha256
	if u := body.Update; u != nil {
		out.Facts.Update = &evidence.Update{Phase: u.Phase, Code: u.Code, BlockedBy: u.BlockedBy, Version: u.Version}
	}
	if t := body.Tunnel; t != nil {
		out.Facts.Tunnel = &evidence.Tunnel{Current: t.Current, Running: t.Running, WasRunning: t.WasRunning,
			Unresolved: t.Unresolved, Exited: t.Exited, ExitCode: t.ExitCode, Signal: t.Signal}
	}
	if body.Ends != nil {
		for _, e := range *body.Ends {
			out.Facts.Ends = append(out.Facts.Ends, evidence.End{At: e.At, Source: e.Source, Phase: e.Phase, Event: e.Event,
				Code: e.Code, State: e.State, ExitCode: e.ExitCode, Signal: e.Signal, Forced: e.Forced})
		}
	}
	return out
}
