package authority

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// AcquireCommand asks for a hold that the desktop keeps by its name.
type AcquireCommand struct {
	// Connection is the connection that asks. The hold belongs to it and ends with
	// it.
	Connection context.Context
}

// AcquireResult is its answer. ID names the hold where it is Done.
type AcquireResult struct {
	Status Status
	Code   string
	ID     string
}

// Acquire takes a hold without waiting for it. What a refusal took is given back.
func (s *Service) Acquire(_ context.Context, cmd AcquireCommand) (*AcquireResult, error) {
	result := &AcquireResult{
		Status: connector.RecordRefused,
		Code:   codeTransition,
	}
	release := s.check(result)
	if release == nil {
		return result, nil
	}
	result.Status, result.Code, result.ID = connector.RecordDone, "", s.deps.IDs.NewID()
	s.keep(cmd.Connection, result.ID, release)
	return result, nil
}

// check takes the slot beside the checks that run under it, nil where it is
// refused. The owner's Stop or removal ends it, and then its release gives nothing
// back.
func (s *Service) check(result *AcquireResult) func() {
	if s.deps.Desktop.Facts().Closed {
		return nil
	}
	release := s.deps.Slot.Hold(func() {})
	if release == nil {
		result.Code = codeRunning
		return nil
	}
	return release
}

// keep names a hold taken for a connection. One that is over by now gives it back
// at once.
func (s *Service) keep(connection context.Context, id string, release func()) {
	taken := &named{
		connection: connection.Done(),
		release:    release,
	}
	s.names.Lock()
	defer s.names.Unlock()
	s.named[id] = taken
	taken.forget = s.deps.Timers.AfterFunc(connection, clientport.AfterFuncParams{Release: func() { s.end(id, taken.connection) }})
}
