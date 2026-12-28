package authority

import "context"

// named is one hold that the desktop keeps by its name. It belongs to the
// connection that took it: only that connection gives it back, and it ends with the
// connection.
type named struct {
	// connection is closed where the connection that took it ends. The transport
	// serves every request of one connection under the same one.
	connection <-chan struct{}
	release    func()
	// forget ends the watch over the connection.
	forget func() bool
}

// ReleaseCommand gives a hold of the asking connection back.
type ReleaseCommand struct {
	ID         string
	Connection context.Context
}

// ReleaseResult says nothing: a hold that the connection does not have is no error.
// It was given back before, or was never its own.
type ReleaseResult struct{}

// Release ends the hold of that name, once.
func (s *Service) Release(_ context.Context, command ReleaseCommand) (*ReleaseResult, error) {
	s.end(command.ID, command.Connection.Done())
	return &ReleaseResult{}, nil
}

// keep names a hold taken for a connection. One that is over by now gives it back
// at once.
func (s *Service) keep(connection context.Context, id string, release func()) {
	taken := &named{connection: connection.Done(), release: release}
	s.names.lock()
	defer s.names.unlock()
	s.named[id] = taken
	taken.forget = s.deps.AfterFunc(connection, func() { s.end(id, taken.connection) })
}

func (s *Service) end(id string, connection <-chan struct{}) {
	s.names.lock()
	taken := s.named[id]
	if taken == nil || taken.connection != connection {
		s.names.unlock()
		return
	}
	delete(s.named, id)
	s.names.unlock()
	taken.forget()
	taken.release()
}
