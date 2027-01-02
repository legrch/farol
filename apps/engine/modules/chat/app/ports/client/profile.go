package client

// ProfileRoot is the qualified root of the selected profile. Qualify answers
// whether it is still the one that was qualified.
type ProfileRoot interface {
	Qualify() error
}
