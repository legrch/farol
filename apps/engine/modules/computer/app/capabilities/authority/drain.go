package authority

import (
	"context"
	"errors"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// drain is one change of the folders that stops the running connector itself.
// It keeps one order: admit the original stop, stop and confirm the connector,
// stop_ack, settings_intent before the write, the stopped settings, settings_ack,
// cleanup_intent, remove the verification receipt and read it back,
// cleanup_ack, prerequisite_complete, and only then the change.
type drain struct {
	s *Capability
	// result is told what was stopped as it happens.
	result *ChangeResult
	// The settings the change was admitted over, as current reads them.
	revision  uint64
	computer  uint64
	connector uint64
	consent   string
	binding   identity.Binding
	request   journal.StopRequest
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

func (s *Capability) drained(
	ctx context.Context, command *document.Object, result *ChangeResult, apply func() Outcome,
) Outcome {
	saved := s.deps.Records.Current(ctx)
	// Settings that cannot be read are no change under way: the owner is told
	// that they cannot, and nothing is drained over them. A writer that is lost
	// shows none: its owner holds what the command was to take away.
	if saved == nil {
		s.deps.Records.Miss(ctx)
		return s.refused(ctx, codeUnavailable)
	}
	if s.deps.Slot.Busy() || s.deps.Starts.State().Starting {
		return s.refused(ctx, codeTransition)
	}
	free := s.deps.Slot.Claim()
	if free == nil {
		return s.refused(ctx, codeTransition)
	}
	defer free()
	// A record that cannot be read, as behind an Access Store left unread by a
	// write of unknown end, is no change under way either.
	pending, err := pendingContinuity(ctx, s.deps.Continuity)
	if err != nil {
		return s.refused(ctx, codeUnavailable)
	}
	if pending {
		return s.refused(ctx, codeTransition)
	}
	requested, named := command.Member("workspaceId")
	target := drainedFolder(saved, requested)
	binding := s.deps.Session.Binding()
	if named && target == nil || binding == nil || !s.deps.Starts.State().Running {
		return s.refused(ctx, codeTransition)
	}
	// The journal takes the settings of a stop only under the generation of the
	// connector it stopped. A connector of another one is not stopped: the
	// settings could never follow.
	if binding.ConnectorGeneration != strconv.FormatUint(saved.Count("connectors.secureMcp.generation"), 10) {
		return s.refused(ctx, codeTransition)
	}
	d := &drain{
		s:         s,
		result:    result,
		binding:   *binding,
		consent:   settings.ConsentDigest(saved),
		revision:  saved.Count("revision"),
		computer:  saved.Count("computer.generation"),
		connector: saved.Count("connectors.secureMcp.generation"),
	}
	number := func(n uint64) string { return strconv.FormatUint(n, 10) }
	d.request = journal.StopRequest{
		OperationID:         s.deps.IDs.NewID(),
		CommandKind:         command.Text("kind"),
		Purpose:             "workspace-change",
		RequestDigest:       journal.RequestDigest(command, d.revision, d.computer, d.connector),
		CommandDigest:       journal.CommandDigest(command),
		SettingsDigest:      settings.DocumentDigest(saved),
		ConsentDigest:       d.consent,
		ExpectedRevision:    number(d.revision),
		ComputerGeneration:  number(d.computer),
		ConnectorGeneration: number(d.connector),
		StopEffectID:        s.deps.IDs.NewID(),
		SettingsEffectID:    s.deps.IDs.NewID(),
		CleanupEffectID:     s.deps.IDs.NewID(),
	}
	if target != nil {
		d.request.WorkspaceID, d.request.Root = target.Text("workspaceId"), target.Text("root")
	}
	return d.run(ctx, apply)
}

// drainedFolder is the saved drainedFolder of that identity, nil where there is none.
func drainedFolder(saved *document.Object, id any) *document.Object {
	for _, member := range saved.List("computer.workspaces") {
		if workspace, _ := member.(*document.Object); workspace.Text("workspaceId") == id {
			return workspace
		}
	}
	return nil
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

// holds says the stop may still write: no Quit, no unresolved
// connector effect, and the generations it was admitted over, none unknown.
func (d *drain) holds(ctx context.Context) bool {
	deps := d.s.deps
	if deps.Desktop.Facts().Closed || deps.Starts.State().Unresolved {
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
	// The stop is recorded under the turn of the halt: an owner's Stop that runs
	// now ends before it, and one asked after it finds it in the journal.
	var admitted journal.StopRequest
	halted, err := d.s.halt(ctx, capabilityport.OriginalHalt{Parent: d.request.OperationID,
		Admit: func(ctx context.Context) bool {
			d.admitted = true
			begun, err := deps.Stops.Begin(ctx, d.request)
			if err != nil {
				return false
			}
			admitted = begun.Entry.Request
			return begun.First && begun.Entry.Phase == journal.StopEffectIntent &&
				admitted.RuntimeID == d.binding.RuntimeID &&
				admitted.BackendGeneration == d.binding.BackendGeneration && admitted.BuildID == d.binding.BuildID
		}})
	if err != nil {
		return unconfirmed
	}
	closure := halted.Closure
	// A proof counts only where it is of the Stop this halt began.
	stopped := deps.Lifecycle.ConfirmedStop(ctx, halted.Revision)
	if stopped == nil || !closure.Closed || closure.RuntimeID != admitted.RuntimeID ||
		closure.BackendGeneration != admitted.BackendGeneration {
		return unconfirmed
	}
	d.result.ConnectorStopped = true
	return d.advance(ctx, journal.StopAcknowledged, &journal.StopClosure{
		EffectID:            d.request.StopEffectID,
		BackendGeneration:   admitted.BackendGeneration,
		RuntimeID:           admitted.RuntimeID,
		LifecycleID:         stopped.LifecycleID,
		StopRevision:        stopped.StopRevision,
		PreparationRevision: stopped.PreparationRevision,
		ClosureOperationID:  closure.OperationID,
		ClosureDigest:       closure.Digest,
	}, nil, nil, nil)
}

// record writes the stopped settings between their intent and acknowledgement,
// then records the cleanup and completes the original stop.
func (d *drain) record(ctx context.Context) step {
	deps := d.s.deps
	stopped := deps.Records.RecordStop(ctx, capabilityport.AuthorityRecordsStopParams{
		Selection: settings.Selection{
			EffectID:            d.request.SettingsEffectID,
			ExpectedRevision:    d.revision,
			ExpectedDigest:      d.request.SettingsDigest,
			ComputerGeneration:  d.computer,
			ConnectorGeneration: d.connector,
			ConsentDigest:       d.consent,
		},
		At: deps.Now(),
		Admit: func(ctx context.Context, plan journal.StopSettingsPlan) error {
			_, err := deps.Stops.Advance(ctx, capabilityport.AdvanceParams{
				ParentID: d.request.OperationID,
				Phase:    journal.StoppedSettingsIntent,
				Plan:     &plan,
			})
			return err
		},
		Current: func() bool { return d.holds(ctx) },
	})
	if stopped.Recorded.Status != Done {
		return unconfirmed
	}
	d.result.SettingsStopped = true
	if d.advance(ctx, journal.StoppedSettingsAcknowledged, nil, nil, &stopped.Receipt, nil) != confirmed {
		return unconfirmed
	}
	revision, err := strconv.ParseUint(stopped.Receipt.Revision, 10, 64)
	if err != nil {
		return unconfirmed
	}
	d.revision = revision
	if !d.current(ctx) || d.advance(ctx, journal.StopCleanupIntent, nil, nil, nil, nil) != confirmed {
		return unconfirmed
	}
	id, effect := d.request.OperationID, d.request.CleanupEffectID
	removal := journal.Removal{
		ParentOperationID: id,
		EffectID:          effect,
	}
	cleanup := &journal.StopCleanupReceipt{
		EffectID:          effect,
		BackendGeneration: d.binding.BackendGeneration,
		RuntimeID:         d.binding.RuntimeID,
		Digest:            removal.Digest(),
	}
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
	if _, err := d.s.deps.Stops.Advance(ctx, capabilityport.AdvanceParams{
		ParentID: d.request.OperationID,
		Phase:    phase,
		Closure:  closure,
		Plan:     plan,
		Saved:    saved,
		Cleanup:  cleanup,
	}); err != nil {
		return unconfirmed
	}
	return confirmed
}

// errContinuity is the closed failure for a record that cannot be read as one
// consistent state. It names no cause.
var errContinuity = errors.New("computer continuity status unavailable")

// pendingContinuity reports a change of a folder's identity that still restricts
// or is still recorded. A record that cannot be read is pending, and so is one
// with a recorded delivery claim or with more than one change under way.
func pendingContinuity(ctx context.Context, custody repoport.ContinuityCustody) (bool, error) {
	if custody == nil || ctx == nil || ctx.Err() != nil {
		return true, errContinuity
	}
	state, err := custody.TransitionStatus(ctx)
	if err != nil {
		return true, err
	}
	if state.Delivery != "not_recorded" {
		return true, errContinuity
	}
	recorded := 0
	for _, entry := range state.Journal.Entries {
		if entry.DischargedBy == "" && entry.Phase != journal.Committed && entry.Phase != journal.Refused {
			recorded++
		}
	}
	if recorded > 1 {
		return true, errContinuity
	}
	return state.Restricted || recorded == 1, nil
}
