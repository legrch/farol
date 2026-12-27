package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// ChangeCommand is one owner command that asks to change something.
type ChangeCommand struct {
	// Command is the command as the desktop parsed it, its members in the order
	// it holds them: the digests of a stop are taken over its text.
	Command *document.Object
	// Apply makes the change once it is admitted and answers what became of it.
	// It runs under the reservation of a command that holds it.
	Apply func(context.Context) (capability.Recorded, error)
	// Announce tells the owner of what the change writes that it is about to be
	// made, once the command is admitted and before anything is stopped for it.
	// Where the change is then not made, unmade is called: refused says that the
	// answer is a refusal, and otherwise nobody knows what became of what was
	// asked before the change. The code it then returns, where there is one, says
	// that a restart may give back what was taken away, and is answered in place
	// of the Stop's own. It may be absent.
	Announce func(context.Context) (unmade func(refused bool) (code string))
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
	Held
}

// AdmitQuery asks whether a command of this kind could be admitted now.
type AdmitQuery struct{ Kind admission.Command }

// AdmitResult is the code that would refuse it, empty where none does.
type AdmitResult struct{ Code string }

// Admit is the first look of Change alone, for an owner that has long checks to
// make before the change: it takes, stops and writes nothing, and it promises
// nothing. Change looks again.
func (s *Service) Admit(_ context.Context, query AdmitQuery) (*AdmitResult, error) {
	rule, known := admission.Of(query.Kind)
	switch {
	case s.deps.Records == nil:
		return &AdmitResult{Code: codeUnavailable}, nil
	case !known:
		return &AdmitResult{Code: codeInput}, nil
	case s.deps.Desktop.Closed():
		return &AdmitResult{Code: codeTransition}, nil
	}
	if code := rule.Refusal(s.facts()); code != "" && !(code == admission.ConnectorStop && s.changing()) {
		return &AdmitResult{Code: code}, nil
	}
	if rule.Changes() && s.taken() {
		return &AdmitResult{Code: codeTransition}, nil
	}
	return &AdmitResult{}, nil
}

// Change admits one command and makes its change. Once admitted it runs to its
// end whatever becomes of the caller. A desktop that quits, or that an installed
// update holds until it is called off, admits none.
func (s *Service) Change(ctx context.Context, command ChangeCommand) (*ChangeResult, error) {
	result := &ChangeResult{}
	result.Outcome = s.change(context.WithoutCancel(ctx), command, result)
	return result, nil
}

func (s *Service) change(ctx context.Context, command ChangeCommand, result *ChangeResult) (outcome Outcome) {
	if s.deps.Records == nil {
		return s.refused(ctx, codeUnavailable)
	}
	if command.Command == nil || command.Apply == nil {
		return s.refused(ctx, codeInput)
	}
	kind := admission.Command(command.Command.Text("kind"))
	rule, known := admission.Of(kind)
	if !known {
		return s.refused(ctx, codeInput)
	}
	if s.deps.Desktop.Closed() {
		return s.refused(ctx, codeTransition)
	}
	// A check that lasts between its calls would refuse every change until it
	// ends or its time runs out. A revocation ends it, unless something else
	// refuses the command anyway.
	if admission.Revokes(kind, command.Command.Text("access")) && !s.deps.Desktop.AgentActive() && !s.taken() {
		s.deps.Connector.EndChecks()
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
		recorded, err := command.Apply(asked)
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
		if command.Announce == nil {
			return func() {}
		}
		unmade := command.Announce(ctx)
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
	release, held := s.try(AuthorityChange, kind)
	if release == nil {
		result.Held = held
		return s.refused(ctx, codeTransition)
	}
	defer release()
	// The first look named the refusal without the reservation. A start may have
	// run whole since, and a Quit begun, so the facts are judged again now that
	// no other holder can move them.
	if s.deps.Desktop.Closed() {
		return s.refused(ctx, codeTransition)
	}
	if code := rule.Refusal(s.facts()); code != "" {
		return s.refused(ctx, code)
	}
	// Taking access away waits for no stop that cannot be had, and for nothing
	// that cannot be read: the settings owner withdraws the approval before it
	// writes, so what may still run gets nothing it had.
	reduces := admission.Reduces(kind, command.Command.Text("access"), command.Command.Text("commands"))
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
		switch admission.Select(unconfirmed, s.deps.Connector.Running()) {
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
		free, claimed := s.deps.Connector.Claim()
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
		runs := s.deps.Connector.Running()
		if runs && s.unsaved(ctx, command.Command) {
			return s.refused(ctx, codeTransition)
		}
		defer announce()()
		// running says a connector ran that nothing confirmed stopped.
		var running bool
		switch {
		case runs:
			_, err := s.deps.Connector.Halt(ctx, capability.OriginalHalt{})
			result.ConnectorStopped = err == nil
			unstopped = err != nil || s.deps.Connector.Unresolved()
			running = unstopped
		case !unstopped:
			// Nothing asked, for whatever reason, is nothing confirmed.
			asked, err := s.deps.Connector.StopIdle(ctx)
			unstopped = err != nil || !asked
		}
		outcome = apply()
		// The success says that nothing confirmed the stop. What the writer
		// says of it itself stays, unless a connector ran.
		if unstopped && outcome.Status == Done && (running || outcome.Code == "") {
			outcome.Code = codeUnconfirmed
		}
		if result.ConnectorStopped {
			// The proof of a connection that ended says nothing more: as after
			// a Stop, and nothing reads one that stays.
			_ = s.deps.Receipts.Clear(ctx)
		}
		return outcome
	}
	defer announce()()
	asked, err := s.deps.Connector.StopIdle(ctx)
	if err != nil {
		return s.unknown(ctx, codeUnconfirmed)
	}
	// Its own looks found an original stop or a tunnel: nothing was asked.
	if !asked {
		return s.refused(ctx, codeTransition)
	}
	return apply()
}

// stopUnproven answers a change which gives access over a Stop that was not
// confirmed. Where an original stop restricts, neither waiting nor another Stop
// ends that: only the next core does.
func (s *Service) stopUnproven(ctx context.Context) Outcome {
	// Also where the journal cannot be read, by what it last knew.
	if ledger, _ := s.deps.Stops.Status(ctx); ledger.Pending() {
		return s.refused(ctx, codeStopUnfinished)
	}
	return s.unknown(ctx, codeUnconfirmed)
}

// unsaved reports a command for a folder that is not saved, which is none to
// stop for.
func (s *Service) unsaved(ctx context.Context, command *document.Object) bool {
	id, named := command.Member("workspaceId")
	saved := s.deps.Records.Current(ctx)
	return named && saved != nil && folder(saved, id) == nil
}

// unsettled reports a connector effect without a known end, or a saved outcome
// that is not known. A drain refuses over either, as over an unconfirmed Stop.
func (s *Service) unsettled(ctx context.Context) bool {
	saved := s.deps.Records.Current(ctx)
	return s.deps.Connector.Unresolved() || saved != nil && settings.Uncertain(saved)
}

// changing reports a change under way that has the slot of a connector which
// neither runs nor starts: the refusal names its holder, not the connector.
func (s *Service) changing() bool {
	return s.taken() && !s.deps.Connector.Running() && !s.deps.Connector.Starting()
}

// facts is who holds the authority now. A connector that is starting holds it
// as a running one does.
func (s *Service) facts() admission.Facts {
	agent := s.deps.Desktop.AgentActive()
	busy, running := s.deps.Connector.Busy(), s.deps.Connector.Running()
	starting := s.deps.Connector.Starting()
	return admission.Facts{
		AgentActive:      agent,
		ConnectorRunning: busy || starting || running,
		Drainable:        !busy && !starting,
	}
}

// ReserveCommand asks for the authority for the connector key change that its
// own owner makes.
type ReserveCommand struct{}

// ReserveResult carries the release of a granted reservation; Release is nil
// where it was refused.
type ReserveResult struct {
	Outcome
	Release func()
	Held
}

// Reserve takes the reservation and the connector's slot for a change of the
// connector key. An unfinished original stop refuses it, and so does a desktop
// that quits or that an installed update holds.
func (s *Service) Reserve(ctx context.Context, _ ReserveCommand) (*ReserveResult, error) {
	return s.reserve(context.WithoutCancel(ctx)), nil
}

func (s *Service) reserve(ctx context.Context) *ReserveResult {
	release, held := s.try(AuthorityChange, admission.Configure)
	if release == nil {
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition), Held: held}
	}
	// Until the reservation is granted, every way out gives it back, a panic of
	// a port included.
	granted := false
	defer func() {
		if !granted {
			release()
		}
	}()
	if s.deps.Desktop.Closed() {
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition)}
	}
	free, claimed := s.deps.Connector.Claim()
	if !claimed {
		return &ReserveResult{Outcome: s.refused(ctx, codeRunning)}
	}
	defer func() {
		if !granted {
			free()
		}
	}()
	switch ledger, err := s.deps.Stops.Status(ctx); {
	case ledger.Pending():
		// The reservation is held here, so no change is under way that would
		// finish it. Also where the journal cannot be read, by what it last knew.
		return &ReserveResult{Outcome: s.refused(ctx, codeStopUnfinished)}
	case err != nil:
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition)}
	}
	granted = true
	both := func() {
		defer release()
		free()
	}
	return &ReserveResult{Outcome: s.answer(ctx, Done, ""), Release: both}
}

// ReservePublicationCommand asks for the authority for a publication of the
// approval as it stands: its own owner makes it, and it changes no setting.
type ReservePublicationCommand struct{}

// ReservePublicationResult carries the release of a granted reservation; Release
// is nil where it was refused.
type ReservePublicationResult struct {
	Outcome
	Release func()
}

// ReservePublication takes the reservation for it. A connector's core serves only
// the publication it began with, so while one starts or runs the publication is
// refused, before anything is withdrawn. Neither a closed desktop nor an
// unfinished original stop is asked about: a new host publishes before the
// desktop said what it knows, and the settings owner answers for the stop.
func (s *Service) ReservePublication(ctx context.Context, _ ReservePublicationCommand) (*ReservePublicationResult, error) {
	ctx = context.WithoutCancel(ctx)
	release, held := s.try(AuthorityChange, "")
	free := func() { release() }
	switch {
	// Asked under the reservation, where no start can begin any more. A start that
	// saves a key first runs under the reservation of that change.
	case held.HeldBy == ConnectorStart || s.deps.Connector.Starting() || s.deps.Connector.Running():
		if release != nil {
			free()
		}
		return &ReservePublicationResult{Outcome: s.refused(ctx, admission.ConnectorStop)}, nil
	case release == nil:
		return &ReservePublicationResult{Outcome: s.refused(ctx, codeTransition)}, nil
	}
	return &ReservePublicationResult{Outcome: s.answer(ctx, Done, ""), Release: free}, nil
}
