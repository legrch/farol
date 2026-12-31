package publication

import "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"

// Known is a copy of the published record, nil without one; the caller holds
// the root state gate.
func (s *Capability) Known() *publication.Known {
	return s.known.Clone()
}
