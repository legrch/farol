package process

import "context"

// ConnectorObserverQuery selects the later connector READ lifetime.
type ConnectorObserverQuery struct {
	Current   ConnectorObservationAuthority
	Workspace ObservationWorkspace
}

// ConnectorObserverResult is the bound observer.
type ConnectorObserverResult struct{ Observer *Observer }

// ConnectorObserver binds that lifetime to this service's retained connector
// child, as NewConnectorObserver does.
func (s *Service) ConnectorObserver(_ context.Context, q ConnectorObserverQuery) (*ConnectorObserverResult, error) {
	observer, err := newConnectorObserver(s, q.Current, q.Workspace)
	if err != nil {
		return nil, err
	}
	return &ConnectorObserverResult{Observer: observer}, nil
}

// ObserveOver observes the physical workspace of one original seal through the
// native observer open builds over that workspace's identity.
func ObserveOver[W ObservationWorkspace](open func(ObservedWorkspace) (W, error)) func(Seal) (ObservationWorkspace, error) {
	return func(seal Seal) (ObservationWorkspace, error) {
		return open(ObservedWorkspace{WorkspaceID: seal.WorkspaceID, Root: seal.Root, RootIdentity: seal.RootIdentity})
	}
}
