package connector

import "github.com/legrch/farol/pkg/id"

// IDs makes the identifiers that a connection shows to a client.
type IDs struct{}

// NewID is one random UUID.
func (IDs) NewID() (string, error) {
	return id.Random{}.New()
}
