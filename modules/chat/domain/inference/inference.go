// Package inference holds the values, codes and pure rules of bounded,
// explicitly selected no-tools plan inference. The application service and the
// transport, ledger and runtime infrastructure all carry these exact values, so
// a code keeps one identity wherever it is produced or matched.
package inference

const (
	PlanBackend    = "chatgpt-plan-responses"
	PublicResource = "https://api.openai.com/v1"
	MaxInputItems  = 128
	MaxInputBytes  = 256 << 10
	MaxOutputBytes = 256 << 10
)

type State string

const (
	NotSent    State = "not_sent"
	Unknown    State = "unknown"
	Failed     State = "failed"
	Completed  State = "completed"
	Suppressed State = "suppressed"
)

// Code carries fixed public-safe categories, never provider messages or credentials.
type Code string

func (c Code) Error() string { return string(c) }

const (
	Invalid               Code = "INFERENCE_INVALID"
	Withdrawn             Code = "INFERENCE_WITHDRAWN"
	CredentialUnavailable Code = "INFERENCE_CREDENTIAL_UNAVAILABLE"
	ScopeMissing          Code = "INFERENCE_SCOPE_MISSING"
	Conflict              Code = "INFERENCE_OPERATION_CONFLICT"
	AlreadyReserved       Code = "INFERENCE_OPERATION_ALREADY_RESERVED"
	PersistenceUnknown    Code = "INFERENCE_PERSISTENCE_UNKNOWN"
	Cancelled             Code = "INFERENCE_CANCELLED"
	PublicationUnknown    Code = "INFERENCE_PUBLICATION_UNKNOWN"
	// CredentialRefreshUnknown is a possible lost token rotation.
	CredentialRefreshUnknown Code = "INFERENCE_CREDENTIAL_REFRESH_UNKNOWN"
)

// Identity separates verified user/client/host identity from catalogue and token epochs.
type AccountIdentity struct {
	Issuer, Subject, ClientID, HostID string
	Epoch                             uint64
}

// ModelSelection is a detached consumer value. Catalogue evidence is not entitlement.
// MODELS' accepted values must be mapped here by its integration owner.
type ModelSelection struct {
	Slug, Effort, CapabilityEvidence string
	CatalogueEpoch                   uint64
}

type Selection struct {
	Backend         string
	Account         AccountIdentity
	ConsentID       string
	ConsentRevision uint64
	Model           ModelSelection
}

// ContextSelection binds an immutable ordered input. Token counts are estimates.
// CONTEXT's accepted bounded value is mapped here, without altering unresolved rounds.
type ContextSelection struct {
	CheckpointID, InputHash     string
	EstimatedTokens, TokenLimit uint64
}

type Binding struct {
	OperationID, ProfileID, BackendGeneration, OwnerID, SessionID string
	Selection                                                     Selection
	Context                                                       ContextSelection
	DeadlineMillis                                                uint64
}

// InputItem is a closed no-tools history value. Prior function call/results may be
// retained as context, but this request grants no function execution capability.
type InputItem struct {
	Kind, Role, Content, CallID, Name, Arguments string
}

// Dispatch is the one no-tools request the transport validates and sends.
type Dispatch struct {
	Model ModelSelection
	Input []InputItem
	// DeadlineMillis is transport metadata, never a Responses body field.
	DeadlineMillis uint64
}

// Credential is transient app-owned material. Never serialize, log or retain it
// in operation/result metadata. The provider must bind it to the original account.
type Credential struct {
	Account                        AccountIdentity
	AccessToken                    string
	RequestedScopes, GrantedScopes []string
	ExpiresAtMillis, Generation    uint64
}

type Outcome struct {
	State State
	// RemoteState preserves observed remote facts when local delivery is suppressed.
	RemoteState      State
	ResponseID, Text string
	Code             Code
	HTTPStatus       int
}
