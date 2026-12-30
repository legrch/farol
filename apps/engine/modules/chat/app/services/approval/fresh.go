package approval

import domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"

const maxSafeMillis = domainapproval.MaxSafeMillis

// fresh samples a high-water clock; subtraction is safe only after ordering and
// safe-integer checks. Rollback is refused, including between callback samples.
// Failed observations may advance the clock watermark, never approval state.
func (s *Service) fresh(observation domainapproval.AccountObservation) error {
	if err := observation.Validate(domainapproval.Invalid); err != nil {
		return err
	}
	now := s.clock.NowMillis()
	if now == 0 || now > maxSafeMillis || now < s.lastNow {
		return domainapproval.Stale
	}
	s.lastNow = now
	if !observation.FreshAt(now) {
		return domainapproval.Stale
	}
	return nil
}
