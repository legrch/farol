package workspace

import "context"

// InspectQuery selects one directory to check; it changes no state.
type InspectQuery ContextQuery

// InspectResult is the checked directory, in the same shape Context discloses.
type InspectResult ContextResult

// Inspect checks directory access without enumerating children. It retains the
// same execution lease, descriptor binding and disclosure policy as Context.
func (s *Service) Inspect(ctx context.Context, request InspectQuery) (*InspectResult, error) {
	result, err := s.directoryContext(ctx, ContextQuery(request), contextOptions{inspectOnly: true})
	return (*InspectResult)(result), err
}
