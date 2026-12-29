package intent

import "github.com/legrch/farol/apps/engine/modules/computer/domain/intent"

// lookup selects the preview of one exact receipt. The caller holds Effects, or
// is a test.
func (s *Service) lookup(receipt intent.Receipt) (*preview, error) {
	s.deps.State.Lock()
	defer s.deps.State.Unlock()
	if s.deps.Root.Unknown() || s.shared == nil {
		return nil, errUnavailable
	}
	c := s.captured[receipt.OperationID]
	if c == nil || c.owner == nil || c.admission == nil || *c.admission != receipt {
		return nil, errNotOwned
	}
	return c, nil
}
