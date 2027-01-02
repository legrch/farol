package client

// IDs makes opaque identities, a new one on each call.
type IDs interface {
	New() (string, error)
}
