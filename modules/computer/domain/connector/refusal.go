package connector

// Refusal is a classified "no" from a connector rule. Its text is the code the
// desktop already answers with; a refused rule writes nothing.
type Refusal string

// Error returns the code.
func (r Refusal) Error() string { return string(r) }

const (
	// RefusedInput: the value does not fit the saved connector any more.
	RefusedInput Refusal = "SETTINGS_INPUT_INVALID"
	// RefusedUnknown: the write would run over, or erase, an unknown outcome.
	RefusedUnknown Refusal = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	// RefusedSuperseded: another write landed first.
	RefusedSuperseded Refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	// RefusedAppUnknown: an app choice over an unknown outcome.
	RefusedAppUnknown Refusal = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
	// RefusedAppChanged: the app was chosen for another tunnel or generation.
	RefusedAppChanged Refusal = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
	// RefusedClientStale and RefusedClientUnsafe say why a stopped connector
	// cannot be resumed with the saved tunnel client.
	RefusedClientStale  Refusal = "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE"
	RefusedClientUnsafe Refusal = "TUNNEL_CLIENT_EXECUTABLE_UNSAFE"
)
