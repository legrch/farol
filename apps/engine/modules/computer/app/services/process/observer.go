package process

import "context"

// ObserverQuery selects the later READ lifetime one observer reads the
// original operation under.
type ObserverQuery struct {
	Current   ObservationAuthority
	Workspace ObservationWorkspace
}

// ObserverResult is the bound observer.
type ObserverResult struct{ Observer *Observer }

// Observer binds that lifetime to this service's original operation, as
// newObserver does.
func (s *Service) Observer(_ context.Context, q ObserverQuery) (*ObserverResult, error) {
	observer, err := newObserver(s, q.Current, q.Workspace)
	if err != nil {
		return nil, err
	}
	return &ObserverResult{Observer: observer}, nil
}
