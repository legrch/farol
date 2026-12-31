package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Writer binds one admitted change and its announcement to the same authority.
type Writer struct {
	Authority *Capability
	// Apply makes the change once it is admitted and answers what became of it.
	// It runs under the reservation of a command that holds it.
	Apply func(context.Context) (connector.Recorded, error)
	// Announce tells the owner of what the change writes that it is about to be
	// made, once the command is admitted and before anything is stopped for it.
	// Where the change is then not made, unmade is called: refused says that the
	// answer is a refusal, and otherwise nobody knows what became of what was
	// asked before the change. The code it then returns, where there is one, says
	// that a restart may give back what was taken away, and is answered in place
	// of the Stop's own. It may be absent.
	Announce func(context.Context) (unmade func(refused bool) (code string))
}

// ChangeCommand is one owner command that asks to change something.
type ChangeCommand struct {
	// Command is the command as the desktop parsed it, its members in the order
	// it holds them: the digests of a stop are taken over its text.
	Command *document.Object
	// The writer enforces the command ceiling against its current document.
	reduceCommands bool
}

// ChangeResult is its answer. Applied says Apply ran, and the outcome is its
// own; otherwise it did not run.
type ChangeResult struct {
	Outcome
	Applied bool
	// ConnectorStopped and SettingsStopped say what a drain did before the
	// change, whatever became of the change: the connector was confirmed
	// stopped, and the stopped settings were written.
	ConnectorStopped, SettingsStopped bool
	capability.Held
}

// Change admits one command and makes its change. Once admitted it runs to its
// end whatever becomes of the caller. A desktop that quits admits none.
func (w Writer) Change(ctx context.Context, command ChangeCommand) (*ChangeResult, error) {
	result := &ChangeResult{}
	result.Outcome = w.change(context.WithoutCancel(ctx), command, result)
	return result, nil
}

func (w Writer) change(ctx context.Context, command ChangeCommand, result *ChangeResult) (outcome Outcome) {
	s := w.Authority
	if s.deps.Records == nil {
		return s.refused(ctx, codeUnavailable)
	}
	if command.Command == nil || w.Apply == nil {
		return s.refused(ctx, codeInput)
	}
	kind := admission.Command(command.Command.Text("kind"))
	rule, known := admission.Of(kind)
	if !known {
		return s.refused(ctx, codeInput)
	}
	if s.deps.Desktop.Facts().Closed {
		return s.refused(ctx, codeTransition)
	}
	// A check that lasts between its calls would refuse every change until it
	// ends or its time runs out. A revocation ends it, unless something else
	// refuses the command anyway.
	if admission.Revokes(kind, command.Command.Text("access")) && !s.deps.Reservation.Changing() {
		s.deps.Slot.EndChecks()
	}
	if code := rule.Refusal(s.facts()); code != "" && !(code == admission.ConnectorStop && s.changing()) {
		return s.refused(ctx, code)
	}
	// unstopped: access is taken away with no stop confirmed, which the write is
	// told.
	var unstopped bool
	apply := func() Outcome {
		result.Applied = true
		asked := ctx
		if unstopped {
			asked = context.WithValue(ctx, capability.NothingStopped{}, true)
		}
		recorded, err := w.Apply(asked)
		if err != nil {
			return s.unknown(ctx, codeWrite)
		}
		switch recorded.Status {
		case Done, Refused, Unknown:
			return Outcome{Status: recorded.Status, Code: recorded.Code, Document: recorded.Document}
		}
		// An answer that says nothing says nothing about the file.
		return s.unknown(ctx, codeWrite)
	}
	announce := func() func() {
		if w.Announce == nil {
			return func() {}
		}
		unmade := w.Announce(ctx)
		return func() {
			if result.Applied {
				return
			}
			if code := unmade(outcome.Status == Refused); code != "" && outcome.Status == Unknown {
				outcome.Code = code
			}
		}
	}
	// The connector key change is one of these: its owner asks Reserve itself.
	if !rule.Changes() {
		return apply()
	}
	release, held := s.deps.Reservation.Take(capability.HolderChange, kind)
	if release == nil {
		result.Held = held
		return s.refused(ctx, codeTransition)
	}
	defer release()
	// The first look named the refusal without the reservation. A start may have
	// run whole since, and a Quit begun, so the facts are judged again now that
	// no other holder can move them.
	if s.deps.Desktop.Facts().Closed {
		return s.refused(ctx, codeTransition)
	}
	if code := rule.Refusal(s.facts()); code != "" {
		return s.refused(ctx, code)
	}
	// Taking access away waits for no stop that cannot be had, and for nothing
	// that cannot be read: the settings owner withdraws the approval before it
	// writes, so what may still run gets nothing it had.
	reduces := admission.Reduces(kind, command.Command, command.reduceCommands)
	var unconfirmed bool
	var failed error
	if rule.Drained {
		unconfirmed, failed = s.deps.Lifecycle.HasUnconfirmedStop(ctx)
	}
	if rule.Drained && !reduces {
		// A child that is no longer alive cannot settle a retained stop: the
		// route is chosen before either way of stopping.
		if failed != nil {
			return s.stopUnproven(ctx)
		}
		switch admission.Select(unconfirmed, s.deps.Starts.State().Running) {
		case admission.Unconfirmed:
			return s.stopUnproven(ctx)
		case admission.Drain:
			defer announce()()
			return s.drained(ctx, command.Command, result, apply)
		}
	}
	// Folder continuity is not asked on this route, although a drain refuses
	// over it. A transition left pending by a restart is settled by nothing: its
	// native holds cannot be made again, and no start and no running core
	// finishes it. Refusing here too would leave the owner no way to change the
	// folders.
	ledger, unread := s.deps.Stops.Status(ctx)
	// A journal that cannot be read admits no change which gives access; what it
	// last knew words that refusal. It refuses nothing that takes access away,
	// and counts there as a Stop that was not confirmed.
	if unread != nil && !reduces {
		if ledger.Pending() {
			return s.refused(ctx, codeStopUnfinished)
		}
		return s.unknown(ctx, codeUnconfirmed)
	}
	// An original stop that restricts holds no change which takes access away:
	// the store then refuses every read, so nothing is served meanwhile, and the
	// settings owner saves the narrower document without publishing it.
	restricted := ledger.Pending()
	if restricted && !reduces {
		// The reservation is held here, so no change is under way.
		return s.refused(ctx, codeStopUnfinished)
	}
	// The reservation refuses a start, not a check: with the slot nothing of the
	// connector begins between its Stop and the end of the change. A
	// verification of a folder claims the slot itself, as the check it is.
	if kind != admission.VerifyFolder {
		free, claimed := s.deps.Slot.Claim()
		if !claimed {
			return s.refused(ctx, admission.ConnectorStop)
		}
		defer free()
	}
	if reduces {
		// A connector that runs is stopped as any Stop stops it, with no
		// original stop that would have to be finished, and the change is made
		// whether or not the stop is confirmed.
		unstopped = failed != nil || unconfirmed || unread != nil || restricted || s.unsettled(ctx)
		runs := s.deps.Starts.State().Running
		if runs && s.unsaved(ctx, command.Command) {
			return s.refused(ctx, codeTransition)
		}
		defer announce()()
		// running says a connector ran that nothing confirmed stopped.
		var running bool
		switch {
		case runs:
			_, err := s.halt(ctx, capability.OriginalHalt{})
			result.ConnectorStopped = err == nil
			unstopped = err != nil || s.deps.Starts.State().Unresolved
			running = unstopped
		case !unstopped:
			// Nothing asked, for whatever reason, is nothing confirmed.
			asked, err := s.stopIdle(ctx)
			unstopped = err != nil || !asked
		}
		outcome = apply()
		// The success says that nothing confirmed the stop. What the writer
		// says of it itself stays, unless a connector ran.
		if unstopped && outcome.Status == Done && (running || outcome.Code == "") {
			outcome.Code = codeUnconfirmed
		}
		return outcome
	}
	defer announce()()
	asked, err := s.stopIdle(ctx)
	if err != nil {
		return s.unknown(ctx, codeUnconfirmed)
	}
	// Its own looks found an original stop or a tunnel: nothing was asked.
	if !asked {
		return s.refused(ctx, codeTransition)
	}
	return apply()
}

// byOwner has the change announced and made as the owner's write.
func (w Writer) byOwner() Writer {
	apply, announce := w.Apply, w.Announce
	mark := func(ctx context.Context) context.Context { return context.WithValue(ctx, capability.ByOwner{}, true) }
	w.Apply = func(ctx context.Context) (connector.Recorded, error) { return apply(mark(ctx)) }
	if announce != nil {
		w.Announce = func(ctx context.Context) func(bool) string { return announce(mark(ctx)) }
	}
	return w
}

// route changes the saved Task route. The Task brackets its own command, so it is
// not told as one of the owner's here; what it announces and saves is his. A nil
// route is the removal of the saved one.
func (s *Capability) route(ctx context.Context, asked, route *document.Object, apply func(context.Context) (connector.Recorded, error)) (*ChangeResult, error) {
	announced := request.RouteForgotten()
	if route != nil {
		announced = request.Change{Edit: settings.Routed(route)}
	}
	announce := func(ctx context.Context) func(bool) string { return s.deps.Records.Announce(ctx, announced) }
	writer := Writer{Authority: s, Apply: apply, Announce: announce}
	return writer.byOwner().Change(ctx, ChangeCommand{Command: asked})
}

// facts is who holds the authority now. A connector that is starting holds it
// as a running one does.
func (s *Capability) facts() admission.Facts {
	busy := s.deps.Slot.Busy()
	state := s.deps.Starts.State()
	return admission.Facts{
		ConnectorRunning: busy || state.Starting || state.Running,
		Drainable:        !busy && !state.Starting,
	}
}

// stopIdle asks the start owner for the lifecycle's Stop of an idle connector.
func (s *Capability) stopIdle(ctx context.Context) (bool, error) {
	// No tunnel runs, so an open session is that of a client that died.
	_, open := s.deps.Session.Binding()
	asked, err := s.deps.Starts.StopIdle(ctx)
	if asked && err == nil {
		s.deps.Ended(open)
	}
	return asked, err
}

// stopUnproven answers a change which gives access over a Stop that was not
// confirmed. Where an original stop restricts, neither waiting nor another Stop
// ends that: only the next core does.
func (s *Capability) stopUnproven(ctx context.Context) Outcome {
	// Also where the journal cannot be read, by what it last knew.
	if ledger, _ := s.deps.Stops.Status(ctx); ledger.Pending() {
		return s.refused(ctx, codeStopUnfinished)
	}
	return s.unknown(ctx, codeUnconfirmed)
}

// unsaved reports a command for a folder that is not saved, which is none to
// stop for.
func (s *Capability) unsaved(ctx context.Context, command *document.Object) bool {
	id, named := command.Member("workspaceId")
	saved := s.deps.Records.Current(ctx)
	return named && saved != nil && drainedFolder(saved, id) == nil
}

// unsettled reports a connector effect without a known end, or a saved outcome
// that is not known. A drain refuses over either, as over an unconfirmed Stop.
func (s *Capability) unsettled(ctx context.Context) bool {
	saved := s.deps.Records.Current(ctx)
	return s.deps.Starts.State().Unresolved || saved != nil && settings.Uncertain(saved)
}

// changing reports a change under way that has the slot of a connector which
// neither runs nor starts: the refusal names its holder, not the connector.
func (s *Capability) changing() bool {
	if !s.deps.Reservation.Changing() {
		return false
	}
	state := s.deps.Starts.State()
	return !state.Running && !state.Starting
}

// halt asks the start owner for its halt under the original stop.
func (s *Capability) halt(ctx context.Context, halt capability.OriginalHalt) (capability.Halted, error) {
	halted, err := s.deps.Starts.Halt(ctx, halt)
	if err != nil {
		return capability.Halted{}, err
	}
	s.deps.Ended(halted.Closure.Closed)
	return halted, nil
}
