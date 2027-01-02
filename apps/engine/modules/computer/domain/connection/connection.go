// Package connection judges saved connector state, socket calls and live
// observations of the control plane.
package connection

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Sample contains detached, normalized observations, not authority.
type Sample struct {
	SnapshotAtMillis       uint64
	RuntimeInstanceID      string
	RuntimeStartedAtMillis uint64
	RuntimeLifecycle       string
	RuntimeLimited         bool
	Live                   bool
	Ready                  bool
	Truncated              bool
	ControlPlane           *ControlPlane
	ResponseDelivery       *Delivery
}

type ControlPlane struct {
	Status           string
	State            string
	Limited          bool
	ObservedAtMillis *uint64
	Details          *ControlPlaneDetails
}

type ControlPlaneDetails struct {
	LastAttemptMillis     *uint64
	LastSuccessMillis     *uint64
	LastErrorMillis       *uint64
	NextRetryMillis       *uint64
	ConsecutiveFailures   uint64
	CurrentPollAgeSeconds float64
	ConfiguredWaitSeconds float64
	EffectiveWaitSeconds  float64
	DeadlineSeconds       float64
	FailureCategory       *string
	HTTPStatus            *uint64
}

type Delivery struct {
	Status           string
	State            string
	Limited          bool
	ObservedAtMillis *uint64
	Details          *DeliveryDetails
}

type DeliveryDetails struct {
	InProgress          uint64
	Attempts            uint64
	Retries             uint64
	Accepted            uint64
	Completed           uint64
	TerminalFailures    uint64
	LastAcceptedMillis  *uint64
	LastCompletedMillis *uint64
	LastFailureMillis   *uint64
	Disposition         string
	FailureCategory     *string
	HTTPStatus          *uint64
}

// Facts is supplied by the trusted host, separately from health data.
type Facts struct {
	NowMillis          uint64
	Current            bool
	ExpectedInstanceID string
	OwnerStopped       bool
	RecoveryRequired   bool
	Reconnecting       bool
}

type State string

const (
	StateRecentTransport State = "recent_transport"
	StateChecking        State = "checking"
	StateReconnecting    State = "reconnecting"
	StateUnavailable     State = "unavailable"
	StateUnobserved      State = "unobserved"
	StateActionRequired  State = "action_required"
	StateStopped         State = "stopped"
)

type Reason string

const (
	reasonOwnerStopped                  Reason = "owner_stopped"
	reasonRecoveryRequired              Reason = "recovery_required"
	reasonNotCurrent                    Reason = "not_current"
	reasonInvalidClock                  Reason = "invalid_clock"
	reasonMissingSnapshot               Reason = "missing_snapshot"
	reasonInvalidInstance               Reason = "invalid_instance"
	reasonInstanceMismatch              Reason = "instance_mismatch"
	reasonInvalidSnapshot               Reason = "invalid_snapshot"
	reasonInvalidEvidence               Reason = "invalid_evidence"
	reasonStaleSnapshot                 Reason = "stale_snapshot"
	reasonTimestampOverflow             Reason = "timestamp_overflow"
	reasonLocalNotLive                  Reason = "local_not_live"
	reasonRuntimeStarting               Reason = "runtime_starting"
	reasonRuntimeDraining               Reason = "runtime_draining"
	reasonLocalNotReady                 Reason = "local_not_ready"
	reasonReconnecting                  Reason = "reconnecting"
	reasonPollingMissing                Reason = "polling_missing"
	reasonPollingLimited                Reason = "polling_limited"
	reasonPollingDisabled               Reason = "polling_disabled"
	reasonPollingUnknown                Reason = "polling_unknown"
	reasonPollingUnsupported            Reason = "polling_unsupported"
	reasonPollingStale                  Reason = "polling_stale"
	reasonPollingStopped                Reason = "polling_stopped"
	reasonFailureUnobserved             Reason = "failure_unobserved"
	reasonAuthorizationRequired         Reason = "authorization_required"
	reasonHTTPUnavailable               Reason = "http_unavailable"
	reasonTransportUnavailable          Reason = "transport_unavailable"
	reasonRequestUnobserved             Reason = "request_unobserved"
	reasonFailureCanceled               Reason = "failure_canceled"
	reasonRecentPollSuccess             Reason = "recent_poll_success"
	reasonNoPollSuccess                 Reason = "no_poll_success"
	reasonStalePollSuccess              Reason = "stale_poll_success"
	reasonWaitingWithoutSuccess         Reason = "waiting_without_success"
	reasonWaitingWithStaleSuccess       Reason = "waiting_with_stale_success"
	reasonBackpressuredWithoutSuccess   Reason = "backpressured_without_success"
	reasonBackpressuredWithStaleSuccess Reason = "backpressured_with_stale_success"
	reasonPollDeadlineExceeded          Reason = "poll_deadline_exceeded"
)

// Observation is presentation only. It cannot clear an unknown effect,
// authorize recovery, or confirm a ChatGPT call or owner-command success.
type Observation struct {
	State                      State
	Reason                     Reason
	ObservedAtMillis           *uint64
	ValidUntilMillis           *uint64
	LastPollSuccessMillis      *uint64
	LastResponseAcceptedMillis *uint64
	NextRetryMillis            *uint64
	LocalReady                 bool
}

func millis(value uint64) *uint64 {
	return &value
}

func bare(state State, reason Reason) Observation {
	return Observation{
		State:  state,
		Reason: reason,
	}
}

func withState(observation Observation, state State, reason Reason) Observation {
	observation.State, observation.Reason = state, reason
	return observation
}

func pending(observation Observation, facts Facts, reason Reason) Observation {
	state := StateChecking
	if facts.Reconnecting {
		state = StateReconnecting
	}
	return withState(observation, state, reason)
}

// Polling holds the local observation of the runtime that passed the check.
type Polling struct {
	ComputerGeneration uint64
	Runtime            string
	Binding            identity.Binding
	State              string
	ObservedAtMillis   uint64
}

// Attempt names an open whose answer was lost, or said that nothing
// was published. It is never permission to open again.
type Attempt struct {
	RequestID   string
	OperationID string
	Unknown     bool
}

// Evidence is the runtime a done start left ready.
type Evidence struct {
	RuntimeGeneration  string
	ComputerGeneration uint64
	BuildID            string
}

// Report is the content-free account of one recovery.
type Report struct {
	Binding             identity.Binding
	ComputerGeneration  uint64
	ConnectorGeneration uint64
	Code                string
	Disposition         string
}
