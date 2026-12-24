package authority

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/domain/admission"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// ChangeCommand is one owner command that asks to change something.
type ChangeCommand struct {
	// Command is the command as the desktop parsed it, its members in the order
	// it holds them: the digests of a stop are taken over its text.
	Command *document.Object
	// Apply makes the change once it is admitted and answers what became of it.
	// It runs under the reservation of a command that holds it.
	Apply func(context.Context) (capability.Recorded, error)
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

// Change admits one command and makes its change. Once admitted it runs to its
// end whatever becomes of the caller. A desktop that quits, or that an installed
// update holds until it is called off, admits none.
func (s *Service) Change(ctx context.Context, command ChangeCommand) (*ChangeResult, error) {
	result := &ChangeResult{}
	result.Outcome = s.change(context.WithoutCancel(ctx), command, result)
	return result, nil
}

func (s *Service) change(ctx context.Context, command ChangeCommand, result *ChangeResult) Outcome {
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
	apply := func() Outcome {
		result.Applied = true
		recorded, err := command.Apply(ctx)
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
	// The connector key change is one of these: its owner asks Reserve itself.
	if !rule.Changes() {
		return apply()
	}
	release, held := s.try(AuthorityChange, kind)
	if release == nil {
		result.Held = held
		return s.refused(ctx, codeTransition)
	}
	defer release(Released{})
	// The first look named the refusal without the reservation. A start or an
	// Agent admission may have run whole since, and a Quit begun, so the facts
	// are judged again now that no other holder can move them.
	if s.deps.Desktop.Closed() {
		return s.refused(ctx, codeTransition)
	}
	if code := rule.Refusal(s.facts()); code != "" {
		return s.refused(ctx, code)
	}
	if rule.Drained {
		// A child that is no longer alive cannot settle a retained stop: the
		// route is chosen before either way of stopping.
		unconfirmed, err := s.deps.Lifecycle.HasUnconfirmedStop(ctx)
		if err != nil {
			return s.unknown(ctx, codeUnconfirmed)
		}
		switch admission.Select(unconfirmed, s.deps.Connector.Running()) {
		case admission.Unconfirmed:
			return s.unknown(ctx, codeUnconfirmed)
		case admission.Drain:
			return s.drained(ctx, command.Command, result, apply)
		}
	}
	// Folder continuity is not asked on this route, although a drain refuses
	// over it. A transition left pending by a restart is settled by nothing: its
	// native holds cannot be made again, and no start and no running core
	// finishes it. Refusing here too would leave the owner no way to change the
	// folders.
	ledger, err := s.deps.Stops.Status(ctx)
	if err != nil {
		return s.unknown(ctx, codeUnconfirmed)
	}
	if ledger.Pending() {
		return s.refused(ctx, codeTransition)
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
			release(Released{})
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
	if ledger, err := s.deps.Stops.Status(ctx); err != nil || ledger.Pending() {
		return &ReserveResult{Outcome: s.refused(ctx, codeTransition)}
	}
	granted = true
	both := func() {
		defer release(Released{})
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
	free := func() { release(Released{}) }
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
