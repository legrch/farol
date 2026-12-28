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
	"github.com/legrch/farol/pkg/envelope"
)

// begin starts a piece of work and names it.
func (a *Adapter) begin(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryBegin
	if r.OperationID == "" || envelope.DecodeBody(r, "ReleaseDeliveryBegin", &body) != nil {
		return envelope.InvalidRequest()
	}
	task, err := a.task(body.Kind, body.Root, body.Body)
	if err != nil {
		return refusal(err)
	}
	begun, err := a.works.Begin(ctx, work.BeginCommand{Work: task})
	if err != nil {
		return refusal(err)
	}
	return answered(wire.ReleaseDeliveryBegun{Work: begun.Work})
}

// task reads the body of one kind.
func (a *Adapter) task(kind, root string, body []byte) (work.Task, error) {
	if !rooted(root) {
		return work.Task{}, errRequest
	}
	switch kind {
	case "find":
		return a.find(body)
	case "download":
		return a.download(root, body)
	case "retain":
		return a.retain(root, body)
	case "discard":
		return a.discard(body)
	case "verify":
		return a.verify(root, body)
	case "reclaim":
		return a.reclaim(root, body)
	case "prepare":
		return a.prepare(root, body)
	case "launch":
		return a.launch(root, body)
	case "unprepare":
		return a.unprepare(root, body)
	case "settle":
		return a.settle(root, body)
	case "sweep":
		return a.sweep(root, body)
	}
	return work.Task{}, errRequest
}

func (a *Adapter) find(raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryFind
	if !decode("ReleaseDeliveryFind", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Find(a.updates.Find, owner.FindQuery{
		Installed: selection.Installed{Version: body.Version, BuildVersion: body.BuildVersion}, Channel: selection.Channel(body.Channel),
	}), nil
}

func (a *Adapter) download(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryDownload
	if !decode("ReleaseDeliveryDownload", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Download(a.updates.Download, func(received func(int64), verifying func()) owner.DownloadCommand {
		return owner.DownloadCommand{Root: root, BuildID: body.BuildId, Image: imageOf(body.Image), Received: received, Verifying: verifying}
	}), nil
}

func (a *Adapter) retain(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryHandle
	if !decode("ReleaseDeliveryHandle", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Retain(a.updates.Retain, owner.RetainCommand{Root: root, Handle: body.Handle}), nil
}

func (a *Adapter) discard(raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryHandle
	if !decode("ReleaseDeliveryHandle", raw, &body) {
		return work.Task{}, errRequest
	}
	return work.Discard(a.updates.Discard, owner.DiscardCommand{Handle: body.Handle}), nil
}

func (a *Adapter) verify(root string, raw []byte) (work.Task, error) {
	body, manifest, ok := a.packed(raw)
	if !ok || body.Image == nil {
		return work.Task{}, errRequest
	}
	return work.Verify(a.updates.Verify, owner.VerifyCommand{Root: root, ID: text(body.DownloadId), Handle: body.Handle, Manifest: manifest, Image: imageOf(*body.Image)}), nil
}

func (a *Adapter) reclaim(root string, raw []byte) (work.Task, error) {
	body, manifest, ok := a.packed(raw)
	if !ok || body.Image != nil {
		return work.Task{}, errRequest
	}
	return work.Reclaim(a.updates.Reclaim, owner.ReclaimCommand{Root: root, ID: text(body.DownloadId), Handle: body.Handle, Manifest: manifest}), nil
}

// packed is a body that names a kept package, whose manifest this build admits.
func (a *Adapter) packed(raw []byte) (body wire.ReleaseDeliveryPackage, manifest selection.Manifest, ok bool) {
	if !decode("ReleaseDeliveryPackage", raw, &body) {
		return body, manifest, false
	}
	manifest, ok = selection.ReadManifest(body.Manifest, a.updates.Pin)
	return body, manifest, ok
}

func (a *Adapter) prepare(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryPrepare
	if !decode("ReleaseDeliveryPrepare", raw, &body) || !clean(body.Slot) {
		return work.Task{}, errRequest
	}
	return work.Prepare(a.updates.Prepare, owner.PrepareCommand{
		Root: root, Slot: body.Slot, Version: body.Version, BuildVersion: body.BuildVersion,
		Digest: body.Digest, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record,
	}), nil
}

func (a *Adapter) launch(root string, raw []byte) (work.Task, error) {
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
	return work.Launch(a.updates.Launch, owner.LaunchCommand{
		UnprepareCommand: owner.UnprepareCommand{Root: root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record},
		Image:            delivery.Image{App: body.App, Digest: body.Digest},
		Desktop:          release.HelperSelfIdentity{PID: pid, ProcessStart: body.ProcessStart},
		Quit:             body.Quit, Presentation: text(body.Presentation), Until: time.UnixMilli(until),
	}), nil
}

func (a *Adapter) unprepare(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliveryUnprepare
	if !decode("ReleaseDeliveryUnprepare", raw, &body) || !clean(body.Slot) {
		return work.Task{}, errRequest
	}
	return work.Unprepare(a.updates.Unprepare, owner.UnprepareCommand{
		Root: root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record,
	}), nil
}

func (a *Adapter) settle(root string, raw []byte) (work.Task, error) {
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
	return work.Settle(a.updates.Settle, command), nil
}

func (a *Adapter) sweep(root string, raw []byte) (work.Task, error) {
	var body wire.ReleaseDeliverySweep
	if !decode("ReleaseDeliverySweep", raw, &body) || !path.IsAbs(body.CodexConfig) {
		return work.Task{}, errRequest
	}
	return work.Sweep(a.sweeper.Next, sweep.NextCommand{Root: root, Codex: body.CodexConfig, Build: body.BuildId, Digest: text(body.Digest)}), nil
}
