package connection

import "math"

const (
	snapshotAge uint64 = 45_000
	successAge  uint64 = 90_000
)

// ObserveOwnerStopped is a fresh presentation observation of a
// confirmed owner stop. Trusted lifecycle code supplies this fact independently
// of detached health data. It carries no readiness, transport or retry claims.
func ObserveOwnerStopped(now uint64) Observation {
	if !timestamp(now) {
		return bare(StateUnobserved, reasonInvalidClock)
	}
	until, ok := add(now, snapshotAge)
	if !ok {
		return bare(StateUnobserved, reasonTimestampOverflow)
	}
	return Observation{
		State:            StateStopped,
		Reason:           reasonOwnerStopped,
		ObservedAtMillis: millis(now),
		ValidUntilMillis: millis(until),
	}
}

// Observe uses only the supplied clock, generation and detached values.
func Observe(facts Facts, sample *Sample) Observation {
	if facts.OwnerStopped {
		return bare(StateStopped, reasonOwnerStopped)
	}
	if facts.RecoveryRequired {
		return bare(StateActionRequired, reasonRecoveryRequired)
	}
	if !facts.Current {
		return bare(StateUnobserved, reasonNotCurrent)
	}
	if !timestamp(facts.NowMillis) {
		return bare(StateUnobserved, reasonInvalidClock)
	}
	if !identifier(facts.ExpectedInstanceID, 128) {
		return bare(StateUnobserved, reasonInvalidInstance)
	}
	if sample == nil {
		return bare(StateUnobserved, reasonMissingSnapshot)
	}
	if !identifier(sample.RuntimeInstanceID, 128) {
		return bare(StateUnobserved, reasonInvalidInstance)
	}
	if sample.RuntimeInstanceID != facts.ExpectedInstanceID {
		return bare(StateUnobserved, reasonInstanceMismatch)
	}
	if !timestamp(sample.SnapshotAtMillis) || !timestamp(sample.RuntimeStartedAtMillis) ||
		sample.SnapshotAtMillis > facts.NowMillis || sample.RuntimeStartedAtMillis > sample.SnapshotAtMillis ||
		!knownLifecycle(sample.RuntimeLifecycle) {
		return bare(StateUnobserved, reasonInvalidSnapshot)
	}
	if !evidenceValid(sample, facts.NowMillis) {
		return bare(StateUnobserved, reasonInvalidEvidence)
	}
	if facts.NowMillis-sample.SnapshotAtMillis > snapshotAge {
		return bare(StateUnobserved, reasonStaleSnapshot)
	}
	until, ok := add(sample.SnapshotAtMillis, snapshotAge)
	if !ok {
		return bare(StateUnobserved, reasonTimestampOverflow)
	}
	accepted := lastAccepted(sample)
	observation := Observation{
		ObservedAtMillis:           millis(sample.SnapshotAtMillis),
		ValidUntilMillis:           millis(until),
		LocalReady:                 sample.Live && sample.Ready && sample.RuntimeLifecycle == "running",
		LastResponseAcceptedMillis: accepted,
	}
	if !sample.Live {
		return pending(observation, facts, reasonLocalNotLive)
	}
	if sample.RuntimeLifecycle == "starting" {
		return pending(observation, facts, reasonRuntimeStarting)
	}
	if sample.RuntimeLifecycle == "draining" {
		return pending(observation, facts, reasonRuntimeDraining)
	}
	if !sample.Ready {
		return pending(observation, facts, reasonLocalNotReady)
	}
	if facts.Reconnecting {
		return withState(observation, StateReconnecting, reasonReconnecting)
	}
	if sample.RuntimeLimited || sample.Truncated {
		return withState(observation, StateUnobserved, reasonPollingLimited)
	}
	poll := sample.ControlPlane
	if poll == nil {
		return withState(observation, StateUnobserved, reasonPollingMissing)
	}
	if poll.Limited {
		return withState(observation, StateUnobserved, reasonPollingLimited)
	}
	switch poll.Status {
	case "disabled":
		return withState(observation, StateUnobserved, reasonPollingDisabled)
	case "unknown", "ok", "degraded":
	default:
		return withState(observation, StateUnobserved, reasonPollingUnsupported)
	}
	if !knownPollingState(poll.State) {
		return withState(observation, StateUnobserved, reasonPollingUnsupported)
	}
	if poll.ObservedAtMillis == nil || poll.Details == nil {
		return withState(observation, StateUnobserved, reasonPollingMissing)
	}
	// Component observed_at records a transition, not the time of this read.
	// Only snapshot_at bounds observation freshness; historical facts never
	// extend that bound or confirm a call from ChatGPT.
	if poll.State == "stopped" {
		return withState(observation, StateUnobserved, reasonPollingStopped)
	}
	details := poll.Details
	if poll.Status == "unknown" && details.LastSuccessMillis != nil {
		return withState(observation, StateUnobserved, reasonPollingUnknown)
	}
	if details.LastSuccessMillis != nil {
		observation.LastPollSuccessMillis = millis(*details.LastSuccessMillis)
	}
	// Succeeded clears the producer's current failure fields together, while
	// retaining last_error as history. Their wall-clock order cannot establish
	// recovery: a later failure may have a numerically earlier timestamp.
	failureOutstanding := poll.Status == "degraded" || poll.State == "backoff" || details.ConsecutiveFailures > 0 || details.FailureCategory != nil || (details.HTTPStatus != nil && *details.HTTPStatus >= 400)
	if failureOutstanding {
		if details.LastErrorMillis == nil {
			if poll.State == "backoff" {
				observation.NextRetryMillis = nextRetry(facts, details)
			}
			return withState(observation, StateUnobserved, reasonFailureUnobserved)
		}
		state, reason := classify(poll)
		observation = withState(observation, state, reason)
		if state == StateUnavailable || poll.State == "backoff" {
			observation.NextRetryMillis = nextRetry(facts, details)
		}
		return observation
	}
	if details.LastSuccessMillis != nil && facts.NowMillis-*details.LastSuccessMillis <= successAge {
		successUntil, ok := add(*details.LastSuccessMillis, successAge)
		if !ok {
			return bare(StateUnobserved, reasonTimestampOverflow)
		}
		observation.ValidUntilMillis = millis(min(until, successUntil))
		observation.LastPollSuccessMillis = millis(*details.LastSuccessMillis)
		return withState(observation, StateRecentTransport, reasonRecentPollSuccess)
	}
	hasStaleSuccess := details.LastSuccessMillis != nil
	switch poll.State {
	case "polling":
		if details.LastAttemptMillis == nil {
			return withState(observation, StateUnobserved, reasonPollingMissing)
		}
		deadline, ok := add(*details.LastAttemptMillis, uint64(math.Ceil(details.DeadlineSeconds*1000)))
		if !ok {
			return bare(StateUnobserved, reasonTimestampOverflow)
		}
		// Snapshot transit time does not renew the original poll budget. A
		// small reported age cannot override its dated original attempt.
		if facts.NowMillis <= deadline && details.CurrentPollAgeSeconds <= details.DeadlineSeconds {
			observation.ValidUntilMillis = millis(min(until, deadline))
			reason := reasonWaitingWithoutSuccess
			if hasStaleSuccess {
				reason = reasonWaitingWithStaleSuccess
			}
			return withState(observation, StateChecking, reason)
		}
		return withState(observation, StateUnobserved, reasonPollDeadlineExceeded)
	case "backpressured":
		reason := reasonBackpressuredWithoutSuccess
		if hasStaleSuccess {
			reason = reasonBackpressuredWithStaleSuccess
		}
		return withState(observation, StateChecking, reason)
	}
	if poll.Status == "unknown" && poll.State != "starting" {
		return withState(observation, StateUnobserved, reasonPollingUnknown)
	}
	reason := reasonNoPollSuccess
	if hasStaleSuccess {
		reason = reasonStalePollSuccess
	}
	if poll.State == "starting" {
		return withState(observation, StateChecking, reason)
	}
	return withState(observation, StateUnobserved, reason)
}
