package connector

import "context"

// PublishCommand publishes the participant sealed at construction.
type PublishCommand struct{}

// PublishResult is empty: an error is the only other answer.
type PublishResult struct{}

// Publish attempts the original participant publication ONCE. Pending duplicate
// calls never dispatch another write. All journal IO occurs outside the gate.
// A late commit, lost reply, error or failed readback leaves liveness unavailable;
// there is no activation-from-status, replay or persisted positive restore API.
func (s *Service) Publish(ctx context.Context, _ PublishCommand) (*PublishResult, error) {
	if err := s.publish(ctx, false); err != nil {
		return nil, err
	}
	return &PublishResult{}, nil
}
