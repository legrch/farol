package custody

import "context"

// ReferenceQuery asks how the tunnel client is given the saved key.
type ReferenceQuery struct{}

// ReferenceResult names the key file, never the key. Stored is false where no
// key is saved.
type ReferenceResult struct {
	Reference string
	Stored    bool
}

// Reference names the saved key and first removes the copies of one that an
// engine which died left; one that stays keeps nobody from starting. It takes no
// turn: a start asks it under the reservation which every key change holds, so no
// key is being stored beside it.
func (s *Service) Reference(context.Context, ReferenceQuery) (*ReferenceResult, error) {
	_ = s.deps.Keys.Sweep()
	stored, err := s.deps.Keys.Stored()
	if err != nil || !stored {
		return &ReferenceResult{}, err
	}
	reference, err := s.deps.Keys.Reference()
	if err != nil {
		return &ReferenceResult{}, err
	}
	return &ReferenceResult{Reference: reference, Stored: true}, nil
}
