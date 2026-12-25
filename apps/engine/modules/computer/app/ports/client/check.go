package client

import "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// ConnectionCheckBinding is the Go owner's observation of the current slot for
// one connection check: its runtime, challenge and proof identity.
type ConnectionCheckBinding struct {
	BuildID, BackendGeneration, RuntimeID, ConnectorGeneration, ComputerGeneration, ChallengeDigest string
	ProofDigest, ProofWorkspaceID                                                                   string
	ProofCurrent                                                                                    bool
	// ProofUnconfirmed: the connector's one verification was begun and gave no
	// proof. Nothing is prepared over it, so no scope covers it.
	ProofUnconfirmed bool
}

// ConnectionCheckSelection is the exact selected app and original
// challenge/attachment. Only trusted host main may propose it. The Go connector
// independently supplies runtime, proof and challenge identity. The renderer
// cannot choose mode or a status nonce.
type ConnectionCheckSelection struct {
	Mode               connector.Mode
	AppName            string
	Model              string
	TunnelID           string
	WorkspaceID        string
	Challenge          string
	ChallengeDigest    string
	AttachmentDigest   string
	ComputerGeneration string
	DocumentDigest     string
}

// ConnectionCheckScopeInput is what one check's scope digest covers: the
// claimed request, the selection with the native proof filled in, and the
// native binding.
type ConnectionCheckScopeInput struct {
	Request  connector.Request
	Selected ConnectionCheckSelection
	Native   ConnectionCheckBinding
}

// ConnectionCheckDigester makes the scope digest the Access Store keeps.
type ConnectionCheckDigester interface {
	ScopeDigest(ConnectionCheckScopeInput) (string, error)
}

// VerificationDisclosure is the verification state a slot's edge built and
// checked inside the lease; the service hands it back unopened and the edge
// encodes it. Observed is the same state as an observation reports it, with
// the check ID the observation echoes.
type VerificationDisclosure interface {
	Observed(checkID *string) VerificationDisclosure
}
