package repo

import (
	"errors"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// CredentialKept is a key write that provably did not replace the key file: the
// previous key, or its absence, is intact. Every other failure leaves unknown
// which key the file holds.
var CredentialKept = errors.New("connector key not replaced")

// CredentialFile is the private file of the control plane key.
type CredentialFile interface {
	// Stored reports whether a key is saved.
	Stored() (bool, error)
	// Digest identifies the saved key; it is false where none is saved.
	Digest() (string, bool, error)
	// Store replaces the key, and removes what an earlier one left beside it. A
	// failure is settled by what the file then holds, where that proves it.
	Store(connector.Secret) error
	// Sweep removes the copies of a key that a store which never ended left. An
	// error says that one may still be there.
	Sweep() error
	// Reference names the saved key to the tunnel client, which reads it
	// itself. It fails where none is saved.
	Reference() (string, error)
}

var (
	// ClaimConsumed: a claim of the challenge exists already.
	ClaimConsumed = errors.New("connector challenge already claimed")
	// ClaimAbsent: the claim failed before any file was created.
	ClaimAbsent = errors.New("connector claim not created")
)

// VerificationClaims are the single-use claims of app verifications. The
// presence of a claim consumes its challenge.
type VerificationClaims interface {
	// Claimed reports whether the challenge is consumed.
	Claimed(challengeSHA256 string) (bool, error)
	// Claim creates the claim of the challenge, exclusively and durably. A
	// failure other than the two above may have left a partial claim.
	Claim(challengeSHA256 string, record []byte) error
}
