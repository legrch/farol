package publication

import "errors"

// Refusal is a refusal made before the call claimed or wrote anything, so its
// caller knows the request had no effect. It keeps the cause's text, identity
// and classification.
type Refusal struct{ Cause error }

func (r *Refusal) Error() string {
	return r.Cause.Error()
}

// Unwrap exposes the cause.
func (r *Refusal) Unwrap() error { return r.Cause }

// Uncertain is a failure of an unknown root: whatever its cause says, an earlier
// or this call's own write has no confirmed outcome. Claimed reports that this
// call had claimed its own write: without it the call itself changed nothing.
type Uncertain struct {
	Cause   error
	Claimed bool
}

func (u *Uncertain) Error() string {
	return u.Cause.Error()
}

// Unwrap exposes the cause.
func (u *Uncertain) Unwrap() error { return u.Cause }

var errPublicationUnknown = errors.New("COMPUTER_PUBLICATION_UNKNOWN")

// Unknown is the outcome of a publication whose Store effect may have
// happened, as composition gives it to the owner of the publication.
func Unknown() error { return errPublicationUnknown }
