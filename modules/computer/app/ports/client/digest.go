package client

import (
	"github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/modules/computer/domain/observation"
)

// ObservationDigester hashes the exact immutable native observation projection.
// Implementations cannot create or replace the observation's authority.
type ObservationDigester interface {
	Digest(observation.Observation) (string, error)
}

// The native digester must match SHA256(JSON.stringify([workspaceId,kind,path,
// expectedHash,content OR ordered [oldText,newText] pairs])). It excludes outer
// operation identity and Turn/Generation/CallID. Plain Go JSON escaping is not
// assumed equivalent. A digest failure precedes journal admission and effects.
type MutationDigestInput struct {
	WorkspaceID string
	Operation   mutation.Operation
}

type MutationDigester interface {
	Digest(MutationDigestInput) (string, error)
	// RequestSize is the encoded length the connector request limit counts.
	RequestSize(MutationDigestInput) (int, error)
}
