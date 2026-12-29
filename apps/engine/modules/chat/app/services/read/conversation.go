package read

// Previews reserves the read-only task for the owner's reset. The reservation
// excludes Prepare and Submit without holding a gate over Computer or the ledger.
type Previews struct{ Owner *Service }

func (p Previews) Reserve() (pending bool, release func(), err error) {
	held, err := p.Owner.take()
	if err != nil {
		return false, nil, err
	}
	// A preview given to Send belongs to the turn now. Its outcome is separate.
	return held != nil && !held.given, func() { p.Owner.release(held) }, nil
}
