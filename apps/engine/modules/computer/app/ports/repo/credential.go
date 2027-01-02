package repo

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CredentialKept is a key write that provably did not replace the key file: the
// previous key, or its absence, is intact. Every other failure leaves unknown
// which key the file holds.
var CredentialKept = errors.New("connector key not replaced")

// CredentialFile is the private file of the control plane key.
type CredentialFile interface {
	// HasCredential reports whether a key is saved.
	HasCredential() (bool, error)
	// DigestCredential identifies the saved key; it is nil where none is saved.
	DigestCredential() (*string, error)
	// SaveCredential replaces the key, and removes what an earlier one left beside it. A
	// failure is settled by what the file then holds, where that proves it.
	SaveCredential(connector.Secret) error
	// SweepCredentials removes the copies of a key that a store which never ended left. An
	// error says that one may still be there.
	SweepCredentials() error
	// ReferenceCredential names the saved key to the tunnel client, which reads it
	// itself. It fails where none is saved.
	ReferenceCredential() (string, error)
}
