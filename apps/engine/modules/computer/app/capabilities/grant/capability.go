// Package grant owns the participant of one connector in the access Store: its
// admission, its readback, its withdrawal and whether their outcome is known.
package grant

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Capability is the connector's participant over the existing sole access
// Store. It has no mutable state, registry, liveness cache or second
// persistence mechanism.
type Capability struct {
	store     repoport.Participants
	profileID string
	clock     clock.Clock
}

var _ capabilityport.ConnectorJournal = (*Capability)(nil)

// Deps are what the participant is made of. ProfileID and Clock are those the
// Store was opened with.
type Deps struct {
	Store     repoport.Participants
	ProfileID string
	Clock     clock.Clock
}

// New refuses a missing Store, Clock or profile.
func New(d Deps) (*Capability, error) {
	if d.Store == nil || d.Clock == nil || d.ProfileID == "" {
		return nil, unavailable()
	}
	return &Capability{
		store:     d.Store,
		profileID: d.ProfileID,
		clock:     d.Clock,
	}, nil
}

func unavailable() *domain.AuthorityFailure {
	return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
}

// publicationUnknown classifies a failure once Admit was attempted. A clean
// refusal from Admit proves nothing was committed and keeps its class; an error
// that already says the effect is unknown (a CommitFailure) is returned as it is.
// Everything else, including a mismatch or readback failure after Admit
// succeeded, may follow a committed participant and is unknown with the
// publication code, the cause staying reachable. cause may be nil.
func publicationUnknown(cause error) error {
	if cause != nil {
		switch kernel.Of(cause) {
		case kernel.Refused, kernel.Unavailable:
			return cause
		}
		if kernel.Marked(cause) {
			return cause
		}
	}
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "authority-store"), cause)
}

// committedUnknown is for a failure after the Store reported a participant
// publication or withdrawal committed: the write stands whatever the cause
// says, so it is always unknown.
func committedUnknown(cause error) error {
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "authority-store"), cause)
}
