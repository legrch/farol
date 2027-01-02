package connection

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Outcome is the answer to one command.
type Outcome struct {
	Status connector.RecordStatus
	Code   string
	// RetryAt is when a start refused for the number made lately is admitted again.
	RetryAt  time.Time
	Attempt  *Attempt
	Evidence *Evidence
	// Gone: the client of a start is proven gone, and that is recorded.
	Gone bool
	// StopSettles permits a later confirmed owner Stop to settle this start or replacement halt.
	StopSettles bool
}

// Refused is the answer of a command that provably did nothing.
func Refused(code domain.ConnectorRefusal) Outcome {
	return Outcome{
		Status: connector.RecordRefused,
		Code:   string(code),
	}
}

// Step is where saving and connecting ended.
type Step string

const (
	StepKeyAdmission     Step = "credential-admission"
	StepKeySaved         Step = "credentials"
	StepConnectAdmission Step = "connection-admission"
	StepConnecting       Step = "connection"
	StepConnected        Step = "complete"
	StepDiscovery        Step = "discovery"
	StepStopping         Step = "stop"
	StepSavedConnection  Step = "saved-connection"
	StepRepair           Step = "repair"
	StepSavedHealth      Step = "saved-health"
	StepSavedComplete    Step = "saved-complete"
	StepHealth           Step = "health"
)

// CodeStep answers a step of saving and connecting that is not confirmed.
const CodeStep = "CONNECTOR_SETUP_STEP_UNCONFIRMED"

// Connected is what a save and connect came to. It names the last step reached.
// Recovery is what can still be settled of the key. Polling is local evidence
// only.
type Connected struct {
	Outcome
	Step     Step
	Recovery *connector.KeyRecovery
	Polling  *Polling
}

// Effects records what this command did, even when a later health check failed.
// A saved key used without a write leaves the credential effect unstarted.
type Effects struct {
	Credentials         string
	Connection          string
	RecoveryDisposition string
}

func (r Connected) Effects() Effects {
	credentials, connection := r.effects()
	disposition := "cleared"
	if credentials == "not-started" {
		disposition = "kept"
	} else if r.Recovery != nil {
		disposition = "held"
	}
	return Effects{
		Credentials:         credentials,
		Connection:          connection,
		RecoveryDisposition: disposition,
	}
}

func (r Connected) effects() (credentials, connection string) {
	const idle = "not-started"
	failure := "unknown"
	if r.Status == connector.RecordRefused {
		failure = "refused"
	}
	switch r.Step {
	case StepKeySaved:
		return failure, idle
	case StepConnectAdmission:
		return "saved", idle
	case StepConnecting:
		return "saved", failure
	case StepSavedConnection, StepRepair:
		return idle, failure
	case StepHealth, StepConnected:
		return "saved", "connected"
	case StepSavedHealth, StepSavedComplete:
		return idle, "connected"
	default:
		return idle, idle
	}
}

// Finish classifies the answer before observers and effects read it. A refused
// write proves nothing was saved by that write. Other uncertain codes cannot
// establish a refusal, even when start admission refused the request.
func (r *Connected) Finish() {
	if r.Status == connector.RecordDone && r.Step != StepConnected {
		r.Outcome = Outcome{
			Status: connector.RecordUnknown,
			Code:   CodeStep,
		}
	}
	if r.Status != connector.RecordRefused {
		return
	}
	switch r.Code {
	case "SETTINGS_WRITE_FAILED", "SETTINGS_NOT_SAVED":
		if r.Step == StepConnecting {
			r.Code = "SETTINGS_NOT_SAVED_KEY_SAVED"
		} else {
			r.Code = "SETTINGS_NOT_SAVED"
		}
	case string(domain.ErrConnectorStopUnconfirmed), CodeEarlierClient, string(domain.ErrConnectorUnknown),
		string(domain.ErrConnectorAppUnknown), "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", CodeStep:
		r.Status = connector.RecordUnknown
	}
}
