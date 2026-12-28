package delivery

import (
	"context"
	"path"
	"strconv"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var beginning = invocation.Call[wire.ReleaseDeliveryBegin, *releasev1.DeliveryBegun]{
	Request: "ReleaseDeliveryBegin", Response: "ReleaseDeliveryBegun", Ended: ended[wire.ReleaseDeliveryBegin],
}

// Begin starts a piece of work and names it.
func (s *Server) Begin(ctx context.Context, in *releasev1.DeliveryBegin) (*releasev1.DeliveryBegun, error) {
	task, err := s.task(in.GetKind(), in.GetRoot(), in.GetBody())
	if err != nil {
		return nil, err
	}
	begun, err := s.works.Begin(ctx, work.BeginCommand{Work: task})
	if err != nil {
		return nil, err
	}
	return &releasev1.DeliveryBegun{Work: begun.Work}, nil
}

// task reads the body of one kind.
func (s *Server) task(kind, root string, body []byte) (work.Task, error) {
	if !rooted(root) {
		return work.Task{}, errRequest
	}
	switch kind {
	case "find":
		return s.find(body)
	case "download":
		return s.download(root, body)
	case "retain":
		return s.retain(root, body)
	case "discard":
		return s.discard(body)
	case "verify":
		return s.verify(root, body)
	case "reclaim":
		return s.reclaim(root, body)
	case "prepare":
		return s.prepare(root, body)
	case "launch":
		return s.launch(root, body)
	case "unprepare":
		return s.unprepare(root, body)
	case "settle":
		return s.settle(root, body)
	case "sweep":
		return s.sweep(root, body)
	}
	return work.Task{}, errRequest
}

func (s *Server) find(raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryFind
	if !decode("ReleaseDeliveryFind", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Find(s.updates.Find, owner.FindQuery{
		Installed: selection.Installed{Version: body.Version, BuildVersion: body.BuildVersion}, Channel: selection.Channel(body.Channel),
	}), nil
}

func (s *Server) download(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryDownload
	if !decode("ReleaseDeliveryDownload", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Download(s.updates.Download, func(received func(int64), verifying func()) owner.DownloadCommand {
		return owner.DownloadCommand{Root: root, BuildID: body.BuildId, Image: imageOf(body.Image), Received: received, Verifying: verifying}
	}), nil
}

func (s *Server) retain(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryHandle
	if !decode("ReleaseDeliveryHandle", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Retain(s.updates.Retain, owner.RetainCommand{Root: root, Handle: body.Handle}), nil
}

func (s *Server) discard(raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryHandle
	if !decode("ReleaseDeliveryHandle", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Discard(s.updates.Discard, owner.DiscardCommand{Handle: body.Handle}), nil
}

func (s *Server) verify(root string, raw []byte) (work.Task, error) {
	body, manifest, ok := s.packed(raw)
	if !ok || body.Image == nil {
		return work.Task{}, errRequest
	}
	return work.Verify(s.updates.Verify, owner.VerifyCommand{Root: root, ID: text(body.DownloadId), Handle: body.Handle, Manifest: manifest, Image: imageOf(*body.Image)}), nil
}

func (s *Server) reclaim(root string, raw []byte) (work.Task, error) {
	body, manifest, ok := s.packed(raw)
	if !ok || body.Image != nil {
		return work.Task{}, errRequest
	}
	return work.Reclaim(s.updates.Reclaim, owner.ReclaimCommand{Root: root, ID: text(body.DownloadId), Handle: body.Handle, Manifest: manifest}), nil
}

// packed is a body that names a kept package, whose manifest this build admits.
func (s *Server) packed(raw []byte) (body wire.ReleaseDeliveryPackage, manifest selection.Manifest, ok bool) {
	if !decode("ReleaseDeliveryPackage", raw, &body) {
		return body, manifest, false
	}
	manifest, ok = selection.ReadManifest(body.Manifest, s.updates.Pin)
	return body, manifest, ok
}

func (s *Server) prepare(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryPrepare
	if !decode("ReleaseDeliveryPrepare", raw, &body) || !clean(body.Slot) {
		return work.Task{}, errRequest
	}
	return work.Prepare(s.updates.Prepare, owner.PrepareCommand{
		Root: root, Slot: body.Slot, Version: body.Version, BuildVersion: body.BuildVersion,
		Digest: body.Digest, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record,
	}), nil
}

func (s *Server) launch(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryLaunch
	if !decode("ReleaseDeliveryLaunch", raw, &body) || !clean(body.Slot) {
		return work.Task{}, errRequest
	}
	pid, err := strconv.ParseInt(body.Pid, 10, 64)
	if err != nil {
		return work.Task{}, errRequest
	}
	until, err := strconv.ParseInt(body.DeadlineMillis, 10, 64)
	if err != nil {
		return work.Task{}, errRequest
	}
	return work.Launch(s.updates.Launch, owner.LaunchCommand{
		UnprepareCommand: owner.UnprepareCommand{Root: root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record},
		Image:            delivery.Image{App: body.App, Digest: body.Digest},
		Desktop:          release.HelperSelfIdentity{PID: pid, ProcessStart: body.ProcessStart},
		Quit:             body.Quit, Presentation: text(body.Presentation), Until: time.UnixMilli(until),
	}), nil
}

func (s *Server) unprepare(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryUnprepare
	if !decode("ReleaseDeliveryUnprepare", raw, &body) || !clean(body.Slot) {
		return work.Task{}, errRequest
	}
	return work.Unprepare(s.updates.Unprepare, owner.UnprepareCommand{
		Root: root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record,
	}), nil
}

func (s *Server) settle(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliverySettle
	if !decode("ReleaseDeliverySettle", raw, &body) || !clean(body.Slot) {
		return work.Task{}, errRequest
	}
	command := owner.SettleCommand{Root: root, Slot: body.Slot, Running: selection.Running{
		Version: body.Version, BuildVersion: body.BuildVersion, BuildID: body.BuildId,
		SourceCommit: body.SourceCommit, SourceTreeDigest: body.SourceTreeDigest, Channel: selection.Channel(body.Channel),
	}}
	if body.Source != nil {
		command.Source = &owner.Source{Digest: text(body.Source.Digest)}
		if body.Source.Image != nil {
			command.Source.Image = imageOf(*body.Source.Image)
		}
	}
	return work.Settle(s.updates.Settle, command), nil
}

func (s *Server) sweep(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliverySweep
	if !decode("ReleaseDeliverySweep", raw, &body) || !path.IsAbs(body.CodexConfig) {
		return work.Task{}, errRequest
	}
	return work.Sweep(s.sweeper.Next, sweep.NextCommand{Root: root, Codex: body.CodexConfig, Build: body.BuildId, Digest: text(body.Digest)}), nil
}
