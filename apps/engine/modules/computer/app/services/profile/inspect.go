package profile

import "context"

// InspectProfileQuery names the state directory whose profile and settings are checked.
type InspectProfileQuery struct {
	StateDirectory string
}

// InspectProfileResult is what the directory records: its Computer, or none, and
// whether settings were saved.
type InspectProfileResult struct {
	ComputerID    string
	SavedSettings bool
}

// InspectProfile checks the saved settings against the profile without opening it.
func (s *Service) InspectProfile(_ context.Context, q InspectProfileQuery) (*InspectProfileResult, error) {
	computer, saved, err := s.inspect(q.StateDirectory, "", nil)
	if err != nil {
		return nil, err
	}
	return &InspectProfileResult{
		ComputerID:    computer,
		SavedSettings: saved,
	}, nil
}
