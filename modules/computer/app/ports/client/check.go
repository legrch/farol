package client

// VerificationDisclosure is the verification state a slot's edge built and
// checked inside the lease; the service hands it back unopened and the edge
// encodes it. Observed is the same state as an observation reports it, with
// the check ID the observation echoes.
type VerificationDisclosure interface {
	Observed(checkID *string) VerificationDisclosure
}
