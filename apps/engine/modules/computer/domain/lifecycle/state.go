package lifecycle

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// State is what one owner remembers of its own lifetime. A marker on disk only
// closes admission; that a Stop was confirmed is known to the owner that
// confirmed it, until a newer Stop or preparation. A new owner knows nothing,
// so it answers unconfirmed.
type State struct {
	stops        int
	preparations int
	published    int
	confirmed    *int
	fresh        *int
}

// Confirmed is the proof of the Stop this owner confirmed.
type Confirmed struct {
	Stop        int
	Preparation int
	// published is how many preparations had started to publish.
	published int
}

// Stops is the revision of the newest Stop of this owner.
func (s *State) Stops() int { return s.stops }

// Prepare forgets a confirmation and admits a preparation that was asked under
// the current revision of the Stops. One asked under an older one was overtaken
// by a Stop and changes nothing.
func (s *State) Prepare(seen int) error {
	if seen != s.stops {
		return domain.ErrLifecycleStopped
	}
	s.preparations++
	s.confirmed = nil
	return nil
}

// Confirming captures what a confirmation asked under a revision of the Stops
// has to still find. One asked under an older one does not speak of the newest
// Stop.
func (s *State) Confirming(seen int) (Confirmed, error) {
	if seen != s.stops {
		return Confirmed{}, domain.ErrLifecycleStop
	}
	return s.Observed(), nil
}

// Publish forgets a confirmation once more, as a preparation that holds the
// lifetime alone starts to write. A Stop proven since the preparation was
// counted spoke of the admission that is about to reopen, and so did a proof
// that has not been recorded yet.
func (s *State) Publish() {
	s.published++
	s.confirmed = nil
}

// Superseded reports whether a Stop arrived since the preparation was admitted.
func (s *State) Superseded(admitted int) bool {
	return s.stops != admitted
}

// Stop counts a Stop and forgets a confirmation.
func (s *State) Stop() {
	s.stops++
	s.confirmed = nil
}

// Observed captures what a confirmation has to still find afterwards.
func (s *State) Observed() Confirmed {
	return Confirmed{
		Stop:        s.stops,
		Preparation: s.preparations,
		published:   s.published,
	}
}

// Confirm records the Stop that was proven, unless a newer Stop or preparation
// arrived during the proof.
func (s *State) Confirm(seen Confirmed) error {
	if seen != s.Observed() {
		return domain.ErrLifecycleStop
	}
	s.confirmed = &seen.Stop
	return nil
}

// Fresh marks the inherited Stop as passed by a fresh start. It acknowledges
// nothing.
func (s *State) Fresh() {
	stops := s.stops
	s.fresh = &stops
}

// Stale withdraws Fresh after a start that failed.
func (s *State) Stale() {
	s.fresh = nil
}

// Unconfirmed reports whether a Stop marker stands for a Stop nobody here has
// confirmed or passed.
func (s *State) Unconfirmed(marked bool) bool {
	return marked && !matches(s.confirmed, s.stops) && !matches(s.fresh, s.stops)
}

// Proof is the acknowledgement of the newest Stop of this owner, if it has one.
func (s *State) Proof() (Confirmed, bool) {
	if s.stops == 0 || !matches(s.confirmed, s.stops) || matches(s.fresh, s.stops) {
		return Confirmed{}, false
	}
	return s.Observed(), true
}

func matches(value *int, stops int) bool {
	return value != nil && *value == stops
}
