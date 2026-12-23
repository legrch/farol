package authority

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// drain is one change of the folders that stops the running connector itself.
// It keeps one order: admit the original stop, stop and confirm the connector,
// stop_ack, settings_intent before the write, the stopped settings, settings_ack,
// cleanup_intent, remove the verification receipt and read it back,
// cleanup_ack, prerequisite_complete, and only then the change.
type drain struct {
	s *Service
	// result is told what was stopped as it happens.
	result *ChangeResult
	// The settings the change was admitted over, as current reads them.
	revision, computer, connector uint64
	consent                       string
	binding                       connector.Binding
	request                       journal.StopRequest
	// admitted says the journal was asked to hold the stop: from there a
	// change that is not applied reads as unknown, not as refused.
	admitted bool
}

// step is what one phase of a drain confirmed.
type step uint8

const (
	confirmed step = iota + 1
	// declined: the phase did nothing.
	declined
	// unconfirmed: what the phase did is not known.
	unconfirmed
)

func (s *Service) drained(
	ctx context.Context, command *document.Object, result *ChangeResult, apply func() Outcome,
) Outcome {
	saved := s.deps.Records.Current(ctx)
	if saved == nil || s.deps.Connector.Busy() || s.deps.Connector.Starting() {
		return s.refused(ctx, codeTransition)
	}
	free, claimed := s.deps.Connector.Claim()
	if !claimed {
		return s.refused(ctx, codeTransition)
	}
	defer free()
	if pending, err := s.deps.Continuity.Pending(ctx); err != nil || pending {
		return s.refused(ctx, codeTransition)
	}
	requested, named := command.Member("workspaceId")
	var target *document.Object
	for _, member := range saved.List("computer.workspaces") {
		if workspace, _ := member.(*document.Object); workspace.Text("workspaceId") == requested {
			target = workspace
			break
		}
	}
	binding, bound := s.deps.Connector.Binding()
	if named && target == nil || !bound || !s.deps.Connector.Running() {
		return s.refused(ctx, codeTransition)
	}
	// The journal takes the settings of a stop only under the generation of the
	// connector it stopped. A connector of another one is not stopped: the
	// settings could never follow.
	if binding.ConnectorGeneration != strconv.FormatUint(saved.Count("connectors.secureMcp.generation"), 10) {
		return s.refused(ctx, codeTransition)
	}
	d := &drain{s: s, result: result, binding: binding, consent: settings.ConsentDigest(saved), revision: saved.Count("revision"),
		computer: saved.Count("computer.generation"), connector: saved.Count("connectors.secureMcp.generation")}
	number := func(n uint64) string { return strconv.FormatUint(n, 10) }
	d.request = journal.StopRequest{
		OperationID: s.deps.NewID(), CommandKind: command.Text("kind"), Purpose: "workspace-change",
		RequestDigest: journal.RequestDigest(command, d.revision, d.computer, d.connector),
		CommandDigest: journal.CommandDigest(command), SettingsDigest: settings.DocumentDigest(saved),
		ConsentDigest: d.consent, ExpectedRevision: number(d.revision),
		ComputerGeneration: number(d.computer), ConnectorGeneration: number(d.connector),
		StopEffectID: s.deps.NewID(), SettingsEffectID: s.deps.NewID(), CleanupEffectID: s.deps.NewID(),
	}
	if target != nil {
		d.request.WorkspaceID, d.request.Root = target.Text("workspaceId"), target.Text("root")
	}
	return d.run(ctx, apply)
}

// run asks current before the drain, before and after each phase, and before
// and after the change.
func (d *drain) run(ctx context.Context, apply func() Outcome) Outcome {
	if !d.current(ctx) {
		return d.withdrawn(ctx)
	}
	for _, phase := range []struct {
		make func(context.Context) step
		code string
	}{{d.stop, codeUnconfirmed}, {d.record, codeWrite}} {
		if !d.current(ctx) {
			return d.withdrawn(ctx)
		}
		made := phase.make(ctx)
		current := d.current(ctx)
		switch {
		case made == declined:
			return d.s.refused(ctx, codeTransition)
		case made != confirmed:
			return d.s.unknown(ctx, phase.code)
		case !current:
			return d.withdrawn(ctx)
		}
	}
	if !d.current(ctx) {
		return d.withdrawn(ctx)
	}
	outcome := apply()
	// The change moved the settings, so this answer is stale by construction:
	// the reply of the original change is the answer either way.
	d.current(ctx)
	return outcome
}

// withdrawn is a drain that is no longer the current one.
func (d *drain) withdrawn(ctx context.Context) Outcome {
	if d.admitted {
		return d.s.unknown(ctx, codeTransition)
	}
	return d.s.refused(ctx, codeTransition)
}

// holds says the stop may still write: no Quit, update or Agent, no unresolved
// connector effect, and the generations it was admitted over, none unknown.
func (d *drain) holds(ctx context.Context) bool {
	deps := d.s.deps
	if deps.Desktop.Closed() || deps.Desktop.AgentActive() || deps.Connector.Unresolved() {
		return false
	}
	shown := deps.Records.Current(ctx)
	return shown != nil && shown.Count("computer.generation") == d.computer &&
		shown.Count("connectors.secureMcp.generation") == d.connector && !settings.Uncertain(shown)
}

// current says further that the revision and the owner's consent stand.
func (d *drain) current(ctx context.Context) bool {
	if !d.holds(ctx) {
		return false
	}
	shown := d.s.deps.Records.Current(ctx)
	return shown != nil && shown.Count("revision") == d.revision && settings.ConsentDigest(shown) == d.consent
}

// stop admits the original stop and ends the connector under it.
func (d *drain) stop(ctx context.Context) step {
	deps := d.s.deps
	if pending, err := deps.Lifecycle.HasUnconfirmedStop(ctx); err != nil || pending {
		return unconfirmed
	}
	if !d.current(ctx) {
		return declined
	}
	d.admitted = true
	entry, first, err := deps.Stops.Begin(ctx, d.request)
	admitted := entry.Request
	if err != nil || !first || entry.Phase != journal.StopEffectIntent || admitted.RuntimeID != d.binding.RuntimeID ||
		admitted.BackendGeneration != d.binding.BackendGeneration || admitted.BuildID != d.binding.BuildID {
		return unconfirmed
	}
	closure, err := d.s.halt(ctx, d.request.OperationID)
	if err != nil {
		return unconfirmed
	}
	stopped, ok := deps.Lifecycle.ConfirmedStop()
	if !ok || !closure.Closed || closure.RuntimeID != admitted.RuntimeID ||
		closure.BackendGeneration != admitted.BackendGeneration {
		return unconfirmed
	}
	d.result.ConnectorStopped = true
	return d.advance(ctx, journal.StopAcknowledged, &journal.StopClosure{
		EffectID: d.request.StopEffectID, BackendGeneration: admitted.BackendGeneration, RuntimeID: admitted.RuntimeID,
		LifecycleID: stopped.LifecycleID, StopRevision: stopped.StopRevision, PreparationRevision: stopped.PreparationRevision,
		ClosureOperationID: closure.OperationID, ClosureDigest: closure.Digest,
	}, nil, nil, nil)
}

// halt ends the connector under the original stop. A step that fails still
// stops and closes it, and then nothing is confirmed.
func (s *Service) halt(ctx context.Context, parentID string) (capability.Closure, error) {
	err := s.deps.Lifecycle.BeginStop(ctx)
	if err == nil {
		err = s.deps.Lifecycle.WaitForStop(ctx)
	}
	// A Stop that could not be asked still ends the connector.
	err = errors.Join(err, s.deps.Connector.Stop(ctx))
	closure, closed := s.deps.Connector.Close(ctx, parentID)
	if err = errors.Join(err, closed); err != nil {
		return closure, err
	}
	return closure, s.deps.Lifecycle.ConfirmStop(ctx)
}

// record writes the stopped settings between their intent and acknowledgement,
// then removes the verification receipt and completes the original stop.
func (d *drain) record(ctx context.Context) step {
	deps := d.s.deps
	recorded, receipt := deps.Records.Stop(ctx, capability.StoppedPublication{
		Selection: settings.Selection{
			EffectID: d.request.SettingsEffectID, ExpectedRevision: d.revision, ExpectedDigest: d.request.SettingsDigest,
			ComputerGeneration: d.computer, ConnectorGeneration: d.connector, ConsentDigest: d.consent,
		},
		At: deps.Now(),
		Admit: func(ctx context.Context, plan journal.StopSettingsPlan) error {
			_, err := deps.Stops.Advance(ctx, d.request.OperationID, journal.StoppedSettingsIntent, nil, &plan, nil, nil)
			return err
		},
		Current: func() bool { return d.holds(ctx) },
	})
	if recorded.Status != Done {
		return unconfirmed
	}
	d.result.SettingsStopped = true
	if d.advance(ctx, journal.StoppedSettingsAcknowledged, nil, nil, &receipt, nil) != confirmed {
		return unconfirmed
	}
	revision, err := strconv.ParseUint(receipt.Revision, 10, 64)
	if err != nil {
		return unconfirmed
	}
	d.revision = revision
	if !d.current(ctx) || d.advance(ctx, journal.StopCleanupIntent, nil, nil, nil, nil) != confirmed {
		return unconfirmed
	}
	id, effect := d.request.OperationID, d.request.CleanupEffectID
	removal, err := deps.Receipts.Remove(ctx, id, effect)
	if err != nil || removal.ParentOperationID != id || removal.EffectID != effect {
		return unconfirmed
	}
	cleanup := &journal.StopCleanupReceipt{EffectID: effect, BackendGeneration: d.binding.BackendGeneration,
		RuntimeID: d.binding.RuntimeID, Digest: removal.Digest()}
	if d.advance(ctx, journal.StopCleanupAcknowledged, nil, nil, nil, cleanup) != confirmed {
		return unconfirmed
	}
	return d.advance(ctx, journal.StopComplete, nil, nil, nil, nil)
}

// advance records the next phase of the original stop.
func (d *drain) advance(
	ctx context.Context, phase journal.StopPhase, closure *journal.StopClosure, plan *journal.StopSettingsPlan,
	saved *journal.StopSettingsReceipt, cleanup *journal.StopCleanupReceipt,
) step {
	if _, err := d.s.deps.Stops.Advance(ctx, d.request.OperationID, phase, closure, plan, saved, cleanup); err != nil {
		return unconfirmed
	}
	return confirmed
}
