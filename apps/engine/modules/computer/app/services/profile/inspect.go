package profile

import "context"

// InspectQuery names the state directory whose profile and settings are checked.
type InspectQuery struct {
	StateDirectory string
}

// InspectResult is what the directory records: its Computer, or none, and
// whether settings were saved.
type InspectResult struct {
	ComputerID    string
	SavedSettings bool
}

// Inspect checks the saved settings against the profile without opening it.
func (s *Service) Inspect(_ context.Context, q InspectQuery) (*InspectResult, error) {
	computer, saved, err := s.inspect(q.StateDirectory, "", nil)
	if err != nil {
		return nil, err
	}
	return &InspectResult{
		ComputerID:    computer,
		SavedSettings: saved,
	}, nil
}
