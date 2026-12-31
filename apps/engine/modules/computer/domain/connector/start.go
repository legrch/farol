package connector

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// FenceRecovery is what the launch recovery of the execution fence left.
type FenceRecovery struct {
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
	Held   bool   `json:"held,omitempty"`
}

// Refuses reports that nothing holds the connector's calls to the fence: no
// recovery concluded, or one left the fence unreconciled with its sentinel down.
// Without a fence record the broker has nothing to refuse with.
func (f *FenceRecovery) Refuses() bool {
	return f == nil || f.Status == "kept" && f.Code == "EXECUTION_FENCE_UNRECONCILED" && !f.Held
}

// StartGate is what the host knows before a start has any effect.
type StartGate struct {
	// OriginalStopClear is false while the owner's Stop restricts authority or
	// could not be read.
	OriginalStopClear bool `json:"originalStopClear"`
	// Unresolved: this process holds a tunnel effect of unknown outcome.
	Unresolved bool `json:"unresolved,omitempty"`
	// Withheld: nothing is served until the owner's next change.
	Withheld bool `json:"withheld,omitempty"`
	// Fence is nil when no launch recovery could keep a record.
	Fence   *FenceRecovery `json:"fence"`
	Running bool           `json:"running,omitempty"`
	Repair  bool           `json:"repair,omitempty"`
}

// AdmitStart refuses a start before anything is stopped or written.
func AdmitStart(settings Settings, gate StartGate) error {
	switch {
	case !gate.OriginalStopClear:
		return domain.ErrConnectorAuthority
	case gate.Unresolved, settings.Uncertain():
		return domain.ErrConnectorUnknown
	case gate.Fence.Refuses():
		return domain.ErrConnectorFence
	case gate.Running && !gate.Repair:
		return domain.ErrConnectorRunning
	// A client over nothing served ends as one of unknown outcome.
	case gate.Withheld:
		return domain.ErrConnectorWithheld
	}
	return nil
}

// AdmitLaunch refuses before the launch contract is opened, over the settings
// as they are after a repair withdrew the previous records.
func AdmitLaunch(settings Settings) error {
	connector := settings.Connector
	switch {
	case settings.Uncertain():
		return domain.ErrConnectorUnknown
	case connector.TunnelClient == nil || connector.TunnelID == nil:
		return domain.ErrConnectorConfigure
	// A key reference alone is not a committed admission.
	case connector.Credential != CredentialStored:
		return domain.ErrConnectorCredential
	}
	return nil
}

// StartStage is the step of an admitted start that ended it.
type StartStage string

const (
	StageVerify     StartStage = "verify"
	StageCredential StartStage = "credential"
	StageOpen       StartStage = "open"
	StageConfigure  StartStage = "configure"
	StageDoctor     StartStage = "doctor"
	StageLaunch     StartStage = "launch"
	StageObserved   StartStage = "observed"
)

// StartFault is what that step reported.
type StartFault struct {
	Stage StartStage `json:"stage"`
	// Code is the failure's own code, empty when it has none.
	Code string `json:"code,omitempty"`
	// Classified: the Go backend answered the open with its own failure.
	Classified bool `json:"classified,omitempty"`
	// Unknown: the step may have had its effect.
	Unknown bool `json:"unknown,omitempty"`
	// Observed is the state a returned launch reported.
	Observed RuntimeState `json:"observed,omitempty"`
	// Withdrawn: admission or recovery was withdrawn while the launch ran.
	Withdrawn bool `json:"withdrawn,omitempty"`
}

// StartOutcome says what to record and answer. The zero value ends at the ready
// runtime.
type StartOutcome struct {
	// Runtime is the observation to save, empty when nothing is recorded.
	Runtime RuntimeState `json:"runtime,omitempty"`
	// Credential is the key record to save, empty when it is left alone.
	Credential Credential              `json:"credential,omitempty"`
	Refusal    domain.ConnectorRefusal `json:"refusal,omitempty"`
}

// ClassifyStart classifies the end of a start step. An effect that may have
// happened is recorded as unknown, never as unreachable or refused, whatever
// else the step reported.
func ClassifyStart(fault StartFault) StartOutcome {
	unknown := StartOutcome{Runtime: RuntimeUnknown, Refusal: domain.ErrConnectorUnknown}
	switch fault.Stage {
	// Checking the client and reading the key have no effect to lose.
	case StageVerify:
		if fault.Code == string(domain.ErrConnectorClientStale) {
			return StartOutcome{Refusal: domain.ErrConnectorClientStale}
		}
		return StartOutcome{Refusal: domain.ErrConnectorClientUnsafe}
	case StageCredential:
		if fault.Code == "CONNECTOR_CREDENTIAL_MISSING" {
			return StartOutcome{Credential: CredentialMissing, Refusal: domain.ErrConnectorCredential}
		}
		return StartOutcome{Refusal: domain.ErrConnectorCredentialStore}
	}
	// Withdrawal ends the waiting, not the ownership of the child: the owner's
	// Stop decides closure, so nothing is published here.
	if fault.Stage == StageLaunch && fault.Withdrawn {
		return StartOutcome{Refusal: domain.ErrConnectorStart}
	}
	if fault.Unknown {
		return unknown
	}
	switch fault.Stage {
	case StageOpen:
		return classifyOpen(fault)
	case StageConfigure:
		return StartOutcome{Runtime: RuntimeUnreachable, Refusal: domain.ErrConnectorConfigure}
	case StageDoctor:
		return StartOutcome{Runtime: RuntimeUnreachable, Refusal: domain.ErrConnectorDoctor}
	case StageLaunch:
		return StartOutcome{Runtime: RuntimeUnreachable, Refusal: domain.ErrConnectorStart}
	case StageObserved:
		switch fault.Observed {
		case RuntimeReady:
			return StartOutcome{Runtime: RuntimeReady}
		case RuntimeUnreachable:
			return StartOutcome{Runtime: RuntimeUnreachable, Refusal: domain.ErrConnectorUnreachable}
		}
	}
	// A step or an observation this rule does not know may have had an effect.
	return unknown
}

func classifyOpen(fault StartFault) StartOutcome {
	switch {
	case fault.Classified:
		return StartOutcome{Refusal: domain.ErrConnectorStart}
	case strings.HasPrefix(fault.Code, "COMPUTER_MCP_"):
		return StartOutcome{Refusal: domain.ErrConnectorStopUnconfirmed}
	case fault.Code == "SECURE_MCP_WORKSPACE_REQUIRED":
		return StartOutcome{Refusal: domain.ErrConnectorWorkspace}
	case fault.Code == "SECURE_MCP_WORKSPACE_LIMIT":
		return StartOutcome{Refusal: domain.ErrConnectorWorkspaceLimit}
	}
	return StartOutcome{Refusal: domain.ErrConnectorStart}
}

// OpenError says how an open ended without a session.
type OpenError struct {
	// Code is the failure's own code, empty when it has none.
	Code string
	// Classified: the backend answered that it published nothing.
	Classified bool
	// Unknown: the session may have been published.
	Unknown bool
}

func (e *OpenError) Error() string {
	return "connector open: " + e.Code
}

// Fault is the open's end as the start rule classifies it.
func (e *OpenError) Fault() StartFault {
	return StartFault{Stage: StageOpen, Code: e.Code, Classified: e.Classified, Unknown: e.Unknown}
}

// Attempt names the coordinates of one connector start.
type Attempt struct {
	ConnectorGeneration  uint64 `json:"connectorGeneration"`
	ComputerGeneration   uint64 `json:"computerGeneration"`
	BuildID              string `json:"buildId"`
	LaunchContractSHA256 string `json:"launchContractSha256"`
	// Phase is the step that failed.
	Phase string `json:"phase"`
}

// Generation is the runtime generation recorded for a start that never had one.
func (a Attempt) Generation() string {
	return digestParts(strconv.FormatUint(a.ConnectorGeneration, 10),
		strconv.FormatUint(a.ComputerGeneration, 10), a.BuildID, a.LaunchContractSHA256, a.Phase)
}

// LostOpenGeneration keeps the identities of an open whose reply was lost as
// the sticky runtime generation.
func LostOpenGeneration(requestID, operationID string) string {
	return digestParts(requestID, operationID)
}

func digestParts(parts ...string) string {
	return digest.Of([]byte(strings.Join(parts, "\x00")))
}

// Intent is what one open asks for. The field order is the digest's input.
type Intent struct {
	BuildID             string `json:"buildId"`
	RuntimeID           string `json:"runtimeId"`
	ComputerGeneration  uint64 `json:"computerGeneration"`
	ConnectorGeneration uint64 `json:"connectorGeneration"`
}

// Digest is the digest of the intent's compact JSON.
func (i Intent) Digest() (string, error) {
	data, err := json.Marshal(i)
	if err != nil {
		return "", err
	}
	return digest.Of(data), nil
}

// Drained reports a runtime Farol drained itself and still owes, so a start that
// is not a repair leaves it saved.
func Drained(settings Settings) bool {
	runtime := settings.Connector.Runtime
	return runtime != nil && runtime.State == RuntimeUnreachable && drained(settings)
}

// StartRevision orders what the lifecycle owner is asked against its Stops: the
// owner's lifetime and the number of its newest Stop.
type StartRevision struct {
	Lifetime string
	Stop     int
}
