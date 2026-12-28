package authority

import "context"

// AcquireCommand asks for a hold that the desktop keeps by its name: the
// reservation for an update, or else the connector's slot for a check, which
// changes nothing and excludes starts.
type AcquireCommand struct {
	Update bool
	// Connection is the connection that asks. The hold belongs to it and ends with
	// it.
	Connection context.Context
}

// AcquireResult is its answer. ID names the hold where it is Done, and Held says
// who has the reservation of a refused update.
type AcquireResult struct {
	Status Status
	Code   string
	ID     string
	Held
	// HandedOff tells an update that has its hold of the tasks handed off, empty
	// where the launch cannot.
	HandedOff string
}

// Acquire takes a hold without waiting for it. What a refusal took is given back.
func (s *Service) Acquire(ctx context.Context, command AcquireCommand) (*AcquireResult, error) {
	result := &AcquireResult{Status: Refused, Code: codeTransition}
	var release func()
	var err error
	if command.Update {
		release, err = s.update(ctx, result)
	} else {
		release = s.check(result)
	}
	if err != nil {
		return nil, err
	}
	if release == nil {
		return result, nil
	}
	result.Status, result.Code, result.ID = Done, "", s.deps.NewID()
	s.keep(command.Connection, result.ID, release)
	if command.Update && s.deps.HandedOff != nil {
		result.HandedOff = s.deps.HandedOff()
	}
	return result, nil
}

// update takes the reservation once nothing is under way, nil where it is refused.
func (s *Service) update(ctx context.Context, result *AcquireResult) (func(), error) {
	quiet, still := s.deps.Desktop.QuietForUpdate()
	if !still {
		result.Code = codeWork
		return nil, nil
	}
	// Asked once no command can begin any more. A desktop that closed before it
	// asked, at Quit or to restore the earlier version, ends its commands with its
	// stop.
	if !s.deps.Desktop.Closed() && s.deps.Executing() {
		quiet()
		result.Code = codeWork
		return nil, nil
	}
	// Nothing begins until the update gives its hold back.
	held, err := s.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil {
		quiet()
		return nil, err
	}
	if held.Release == nil {
		quiet()
		result.Held = held.Held
		return nil, nil
	}
	return func() { held.Release(); quiet() }, nil
}

// check takes the slot beside the checks that run under it, nil where it is
// refused. The owner's Stop or removal ends it, and then its release gives nothing
// back.
func (s *Service) check(result *AcquireResult) func() {
	if s.deps.Desktop.Closed() {
		return nil
	}
	release, claimed := s.deps.Slot.Hold(func() {})
	if !claimed {
		result.Code = codeRunning
		return nil
	}
	return release
}
