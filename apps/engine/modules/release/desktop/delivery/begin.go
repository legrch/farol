package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"strconv"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// run is a piece of work whose request was read.
type run func(context.Context, *work) (any, error)

// begin starts a piece of work and names it.
func (a *Adapter) begin(_ context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryBegin
	if r.OperationID == "" || envelope.DecodeBody(r, "ReleaseDeliveryBegin", &body) != nil || !rooted(body.Root) {
		return envelope.InvalidRequest()
	}
	do, online := a.read(body)
	if do == nil {
		return envelope.InvalidRequest()
	}
	id, err := envelope.NewID()
	if err != nil {
		return refused("update_delivery_unavailable")
	}
	ctx, stop := context.WithCancel(context.Background())
	next := &work{id: id, online: online, stop: stop, changed: make(chan struct{}), done: make(chan struct{})}
	a.mu.Lock()
	defer a.mu.Unlock()
	line, ended := &a.last, a.shut
	if body.Kind == "sweep" {
		line, ended = &a.aside, ended || a.swept
	}
	if ended || *line != nil && !(*line).over {
		stop()
		return refused("update_delivery_busy")
	}
	*line = next
	if online && a.cancelled {
		do = func(context.Context, *work) (any, error) { return nil, delivery.Refuse(delivery.Cancelled) }
	}
	go a.perform(ctx, next, do)
	return answered(wire.ReleaseDeliveryBegun{Work: id})
}

func (a *Adapter) perform(ctx context.Context, w *work, do run) {
	defer w.stop()
	value, err := do(ctx, w)
	var result json.RawMessage
	if err == nil {
		result, err = json.Marshal(value)
	}
	var failure *delivery.Failure
	if err != nil && !errors.As(err, &failure) {
		failure = delivery.Uncertain(delivery.StagingUnknown)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// Whatever a stopped request says, it was the desktop that gave up.
	if failure != nil && !failure.Unknown && w.online && a.cancelled && !w.verified {
		failure = delivery.Refuse(delivery.Cancelled)
	}
	w.result, w.failure, w.over = result, failure, true
	close(w.done)
}

// read is nil for a body that is not one of its kind.
func (a *Adapter) read(b wire.ReleaseDeliveryBegin) (do run, online bool) {
	switch b.Kind {
	case "find":
		return a.find(b), true
	case "download":
		return a.download(b), true
	case "retain", "discard":
		return a.byHandle(b), false
	case "verify", "reclaim":
		return a.byPackage(b), false
	case "prepare":
		return a.prepare(b), false
	case "dispatchIntent":
		return a.dispatchIntent(b), false
	case "recordSpawn":
		return a.recordSpawn(b), false
	case "withdrawRefusal":
		return a.withdrawRefusal(b), false
	case "unprepare":
		return a.unprepare(b), false
	case "settle":
		return a.settle(b), false
	case "sweep":
		return a.sweep(b), false
	}
	return nil, false
}

func (a *Adapter) find(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryFind
	if !decode("ReleaseDeliveryFind", b.Body, &body) {
		return nil
	}
	query := owner.FindQuery{
		Installed: selection.Installed{Version: body.Version, BuildVersion: body.BuildVersion}, Channel: selection.Channel(body.Channel),
	}
	return func(ctx context.Context, _ *work) (any, error) {
		found, err := a.service.Find(ctx, query)
		if err != nil {
			return nil, err
		}
		return foundOf(found.Candidate)
	}
}

func (a *Adapter) download(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryDownload
	if !decode("ReleaseDeliveryDownload", b.Body, &body) {
		return nil
	}
	return func(ctx context.Context, w *work) (any, error) {
		got, err := a.service.Download(ctx, owner.DownloadCommand{
			Root: b.Root, BuildID: body.BuildId, Image: imageOf(body.Image),
			Received: func(bytes int64) {
				a.mu.Lock()
				defer a.mu.Unlock()
				w.received = bytes
				if w.stage == "" {
					w.stage = transferring
					w.step()
				}
			},
			Verifying: func() {
				a.mu.Lock()
				defer a.mu.Unlock()
				w.verified, w.stage = true, verifying
				w.step()
			},
		})
		if err != nil {
			return nil, err
		}
		return wire.ReleaseDeliveryStaged{Handle: got.Handle, DownloadId: got.ID}, nil
	}
}

func (a *Adapter) byHandle(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryHandle
	if !decode("ReleaseDeliveryHandle", b.Body, &body) {
		return nil
	}
	return func(ctx context.Context, _ *work) (any, error) {
		if b.Kind == "retain" {
			retained, err := a.service.Retain(ctx, owner.RetainCommand{Root: b.Root, Handle: body.Handle})
			if err != nil {
				return nil, err
			}
			return wire.ReleaseDeliveryRetained{Record: retained.Record}, nil
		}
		_, err := a.service.Discard(ctx, owner.DiscardCommand{Handle: body.Handle})
		return struct{}{}, err
	}
}

func (a *Adapter) byPackage(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryPackage
	if !decode("ReleaseDeliveryPackage", b.Body, &body) || (body.Image != nil) != (b.Kind == "verify") {
		return nil
	}
	manifest, ok := selection.ReadManifest(body.Manifest, a.service.Pin)
	if !ok {
		return nil
	}
	id := text(body.DownloadId)
	return func(ctx context.Context, _ *work) (any, error) {
		if b.Kind == "reclaim" {
			_, err := a.service.Reclaim(ctx, owner.ReclaimCommand{Root: b.Root, ID: id, Handle: body.Handle, Manifest: manifest})
			return struct{}{}, err
		}
		_, err := a.service.Verify(ctx, owner.VerifyCommand{Root: b.Root, ID: id, Handle: body.Handle, Manifest: manifest, Image: imageOf(*body.Image)})
		if err != nil {
			return nil, err
		}
		return struct{}{}, nil
	}
}

func (a *Adapter) prepare(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryPrepare
	if !decode("ReleaseDeliveryPrepare", b.Body, &body) || !path.IsAbs(body.Slot) || path.Clean(body.Slot) != body.Slot {
		return nil
	}
	command := owner.PrepareCommand{
		Root: b.Root, Slot: body.Slot, Version: body.Version, BuildVersion: body.BuildVersion,
		Digest: body.Digest, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record,
	}
	return func(ctx context.Context, _ *work) (any, error) {
		result, err := a.service.Prepare(ctx, command)
		if err != nil {
			return nil, err
		}
		return wire.ReleaseDeliveryRetained{Record: result.Record}, nil
	}
}

func (a *Adapter) dispatchIntent(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryDispatchIntent
	if !decode("ReleaseDeliveryDispatchIntent", b.Body, &body) || !path.IsAbs(body.Slot) || path.Clean(body.Slot) != body.Slot {
		return nil
	}
	command := owner.DispatchIntentCommand{Root: b.Root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record}
	return func(ctx context.Context, _ *work) (any, error) {
		result, err := a.service.DispatchIntent(ctx, command)
		if err != nil {
			return nil, err
		}
		return wire.ReleaseDeliveryRetained{Record: result.Record}, nil
	}
}

func (a *Adapter) recordSpawn(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryRecordSpawn
	if !decode("ReleaseDeliveryRecordSpawn", b.Body, &body) || !path.IsAbs(body.Slot) || path.Clean(body.Slot) != body.Slot {
		return nil
	}
	pid, err := strconv.ParseInt(body.Pid, 10, 64)
	if err != nil {
		return nil
	}
	start := ""
	if body.ProcessStart != nil {
		start = *body.ProcessStart
	}
	command := owner.RecordSpawnCommand{UnprepareCommand: owner.UnprepareCommand{Root: b.Root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record}, PID: pid, ProcessStart: start}
	return func(ctx context.Context, _ *work) (any, error) {
		result, err := a.service.RecordSpawn(ctx, command)
		if err != nil {
			return nil, err
		}
		return wire.ReleaseDeliveryRetained{Record: result.Record}, nil
	}
}

func (a *Adapter) withdrawRefusal(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryWithdrawRefusal
	if !decode("ReleaseDeliveryWithdrawRefusal", b.Body, &body) || !path.IsAbs(body.Slot) || path.Clean(body.Slot) != body.Slot {
		return nil
	}
	command := owner.WithdrawRefusalCommand{UnprepareCommand: owner.UnprepareCommand{Root: b.Root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record}, Reason: body.Reason, Status: body.Status}
	return func(ctx context.Context, _ *work) (any, error) {
		result, err := a.service.WithdrawRefusal(ctx, command)
		if err != nil {
			return nil, err
		}
		return wire.ReleaseDeliveryRetained{Record: result.Record}, nil
	}
}

func (a *Adapter) unprepare(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliveryUnprepare
	if !decode("ReleaseDeliveryUnprepare", b.Body, &body) || !path.IsAbs(body.Slot) || path.Clean(body.Slot) != body.Slot {
		return nil
	}
	command := owner.UnprepareCommand{Root: b.Root, Slot: body.Slot, Version: body.Version, BuildID: body.BuildId, OperationID: body.OperationId, Record: body.Record}
	return func(ctx context.Context, _ *work) (any, error) {
		result, err := a.service.Unprepare(ctx, command)
		if err != nil {
			return nil, err
		}
		return wire.ReleaseDeliveryRetained{Record: result.Record}, nil
	}
}

func (a *Adapter) settle(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliverySettle
	if !decode("ReleaseDeliverySettle", b.Body, &body) || !path.IsAbs(body.Slot) || path.Clean(body.Slot) != body.Slot {
		return nil
	}
	command := owner.SettleCommand{Root: b.Root, Slot: body.Slot, Running: selection.Running{
		Version: body.Version, BuildVersion: body.BuildVersion, BuildID: body.BuildId,
		SourceCommit: body.SourceCommit, SourceTreeDigest: body.SourceTreeDigest, Channel: selection.Channel(body.Channel),
	}}
	if body.Source != nil {
		command.Source = &owner.Source{Digest: text(body.Source.Digest)}
		if body.Source.Image != nil {
			command.Source.Image = imageOf(*body.Source.Image)
		}
	}
	return func(ctx context.Context, _ *work) (any, error) {
		settled, err := a.service.Settle(ctx, command)
		if err != nil {
			return nil, err
		}
		return settledOf(settled), nil
	}
}

func (a *Adapter) sweep(b wire.ReleaseDeliveryBegin) run {
	var body wire.ReleaseDeliverySweep
	if !decode("ReleaseDeliverySweep", b.Body, &body) || !path.IsAbs(body.CodexConfig) {
		return nil
	}
	command := sweep.NextCommand{Root: b.Root, Codex: body.CodexConfig, Build: body.BuildId, Digest: text(body.Digest)}
	return func(ctx context.Context, _ *work) (any, error) {
		swept, err := a.sweeper.Next(ctx, command)
		if err != nil {
			return nil, err
		}
		return sweptOf(swept), nil
	}
}
