package handoff

import (
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

// admit judges the transition from h to r before any store IO and returns the
// digest the store's reply must carry.
func (s *Service) admit(h *domainhandoff.Head, r domainhandoff.Record) ([32]byte, error) {
	if err := r.ValidateTransition(h.Record, h.Digest); err != nil {
		return [32]byte{}, err
	}
	want, e := s.store.Digest(domainhandoff.CopyRecord(r))
	if e != nil || want == ([32]byte{}) {
		return [32]byte{}, Invalid
	}
	return want, nil
}
