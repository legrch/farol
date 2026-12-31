package publication

import rules "github.com/legrch/farol/apps/engine/modules/computer/domain/publication"

// Known is a copy of the published record, nil without one; the caller holds
// the root state gate.
func (s *Capability) Known() *rules.Known {
	return s.known.Clone()
}
