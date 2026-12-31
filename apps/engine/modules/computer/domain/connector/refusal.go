package connector

// Refusal is a classified "no" from a connector rule. Its text is the code the
// desktop already answers with; a refused rule writes nothing.
type Refusal string

// Error returns the code.
func (r Refusal) Error() string {
	return string(r)
}

const (
	// RefusedInput: the value does not fit the saved connector any more.
	RefusedInput Refusal = "SETTINGS_INPUT_INVALID"
	// RefusedUnknown: the write would run over, or erase, an unknown outcome.
	RefusedUnknown Refusal = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	// RefusedAuthority: another authority change holds or landed first.
	RefusedAuthority Refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	// RefusedAppUnknown: an app choice over an unknown outcome.
	RefusedAppUnknown Refusal = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
	// RefusedAppChanged: the app was chosen for another tunnel or generation.
	RefusedAppChanged Refusal = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
	// RefusedAppNotReady: no ready runtime of this build and these settings.
	RefusedAppNotReady Refusal = "CONNECTOR_APP_VERIFICATION_NOT_READY"
	// RefusedExited: the tunnel client of the runtime ended.
	RefusedExited Refusal = "CONNECTOR_TUNNEL_EXITED"
	// RefusedStop: the tunnel client runs, and what was asked needs it stopped.
	RefusedStop Refusal = "CONNECTOR_STOP_REQUIRED"
	// RefusedClientStale and RefusedClientUnsafe say why a stopped connector
	// cannot be resumed with the saved tunnel client.
	RefusedClientStale  Refusal = "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE"
	RefusedClientUnsafe Refusal = "TUNNEL_CLIENT_EXECUTABLE_UNSAFE"

	// Why a start stops.
	RefusedRunning Refusal = "CONNECTOR_ALREADY_RUNNING"
	RefusedFence   Refusal = "COMPUTER_FENCE_UNHELD"
	// RefusedWithheld: a change of the access is not known as saved, so nothing
	// is served until the owner makes it again.
	RefusedWithheld        Refusal = "SETTINGS_CHANGE_NOT_SAVED"
	RefusedConfigure       Refusal = "CONNECTOR_CONFIGURE_FAILED"
	RefusedCredential      Refusal = "CONNECTOR_CREDENTIAL_REQUIRED"
	RefusedCredentialStore Refusal = "CONNECTOR_CREDENTIAL_STORE_FAILED"
	RefusedStart           Refusal = "CONNECTOR_START_FAILED"
	RefusedStopUnconfirmed Refusal = "CONNECTOR_STOP_UNCONFIRMED"
	// RefusedDisconnected: the owner stopped the connector and did not start it
	// since, so a folder change gives nothing back.
	RefusedDisconnected   Refusal = "CONNECTOR_STOPPED_BY_OWNER"
	RefusedWorkspace      Refusal = "CONNECTOR_WORKSPACE_REQUIRED"
	RefusedWorkspaceLimit Refusal = "CONNECTOR_WORKSPACE_LIMIT"
	RefusedDoctor         Refusal = "CONNECTOR_DOCTOR_FAILED"
	RefusedUnreachable    Refusal = "CONNECTOR_RUNTIME_UNREACHABLE"
	// Why a confirmed close did not settle recovery.
	RefusedRecoveryPending   Refusal = "CONNECTOR_RECOVERY_PENDING_OPERATION"
	RefusedRecoveryAuthority Refusal = "CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE"
	RefusedRecovery          Refusal = "CONNECTOR_RECOVERY_UNAVAILABLE"
)
