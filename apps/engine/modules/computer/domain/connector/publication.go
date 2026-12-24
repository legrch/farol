package connector

import (
	"errors"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Unconfirmed marks a failure that follows an acknowledged or possibly
// committed participant publication as unknown, whatever class its cause
// has. The cause stays reachable; cause may be nil.
func Unconfirmed(cause error) error {
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "connector-owner"), cause)
}

// AfterPublication classifies a failure of an Open step that runs after
// Publish or Resume returned nil, while the participant is written and the
// Open has not yet settled. Such a failure is never a refusal: it is unknown
// with the publication code and its cause stays reachable. An error that
// already says unknown passes through, and nil stays nil.
func AfterPublication(err error) error {
	if err == nil || kernel.Marked(err) {
		return err
	}
	return Unconfirmed(err)
}
