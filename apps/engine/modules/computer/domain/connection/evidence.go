package connection

import "math"

const maxSafeInteger uint64 = 1<<53 - 1

func evidenceValid(sample *Sample, nowMillis uint64) bool {
	if poll := sample.ControlPlane; poll != nil {
		if !pastTimestamp(poll.ObservedAtMillis, sample, nowMillis) {
			return false
		}
		if d := poll.Details; d != nil {
			if !pastTimestamp(d.LastAttemptMillis, sample, nowMillis) || !pastTimestamp(d.LastSuccessMillis, sample, nowMillis) ||
				!pastTimestamp(d.LastErrorMillis, sample, nowMillis) || !optionalTimestamp(d.NextRetryMillis) ||
				d.ConsecutiveFailures > maxSafeInteger || !httpStatus(d.HTTPStatus) ||
				!finiteSeconds(d.CurrentPollAgeSeconds) || !finiteSeconds(d.ConfiguredWaitSeconds) ||
				!finiteSeconds(d.EffectiveWaitSeconds) || !finiteSeconds(d.DeadlineSeconds) {
				return false
			}
			if poll.State == "polling" {
				start := sample.RuntimeStartedAtMillis
				if d.LastAttemptMillis != nil {
					start = *d.LastAttemptMillis
				}
				if d.DeadlineSeconds <= 0 {
					return false
				}
				if start > sample.SnapshotAtMillis {
					// The producer clamps elapsed age to zero when an attempt
					// starts after the root snapshot clock was captured.
					if d.CurrentPollAgeSeconds != 0 {
						return false
					}
				} else if d.CurrentPollAgeSeconds > float64(sample.SnapshotAtMillis-start)/1000+0.001 {
					// Millisecond truncation permits at most one millisecond of rounding.
					return false
				}
			}
		}
	}
	if delivery := sample.ResponseDelivery; delivery != nil {
		if !pastTimestamp(delivery.ObservedAtMillis, sample, nowMillis) {
			return false
		}
		if d := delivery.Details; d != nil {
			if d.InProgress > maxSafeInteger || d.Attempts > maxSafeInteger ||
				d.Retries > maxSafeInteger || d.Accepted > maxSafeInteger ||
				d.Completed > maxSafeInteger || d.TerminalFailures > maxSafeInteger ||
				!pastTimestamp(d.LastAcceptedMillis, sample, nowMillis) || !pastTimestamp(d.LastCompletedMillis, sample, nowMillis) ||
				!pastTimestamp(d.LastFailureMillis, sample, nowMillis) || !httpStatus(d.HTTPStatus) {
				return false
			}
		}
	}
	return true
}

func lastAccepted(sample *Sample) *uint64 {
	delivery := sample.ResponseDelivery
	if sample.RuntimeLimited || sample.Truncated || delivery == nil || delivery.Limited ||
		(delivery.Status != "ok" && delivery.Status != "degraded") ||
		!identifier(delivery.State, 32) || delivery.ObservedAtMillis == nil ||
		delivery.Details == nil {
		return nil
	}
	details := delivery.Details
	if details.Accepted == 0 || details.LastAcceptedMillis == nil || !identifier(details.Disposition, 32) ||
		(details.FailureCategory != nil && !failureCategory(*details.FailureCategory)) {
		return nil
	}
	return millis(*details.LastAcceptedMillis)
}

func nextRetry(facts Facts, details *ControlPlaneDetails) *uint64 {
	if details.NextRetryMillis == nil || *details.NextRetryMillis < facts.NowMillis {
		return nil
	}
	return millis(*details.NextRetryMillis)
}

func timestamp(value uint64) bool {
	return value > 0 && value <= maxSafeInteger
}

func optionalTimestamp(value *uint64) bool {
	return value == nil || timestamp(*value)
}

// Components are read after the root snapshot clock is captured. Their
// transitions may be newer than that clock, but never newer than the consumer.
func pastTimestamp(value *uint64, sample *Sample, nowMillis uint64) bool {
	return value == nil || timestamp(*value) && *value >= sample.RuntimeStartedAtMillis && *value <= nowMillis
}

func finiteSeconds(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= float64(maxSafeInteger)/1000
}

func httpStatus(value *uint64) bool {
	return value == nil || *value >= 100 && *value <= 599
}

func identifier(value string, limit int) bool {
	if len(value) == 0 || len(value) > limit {
		return false
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-') {
			return false
		}
	}
	return true
}

func knownLifecycle(value string) bool {
	return value == "starting" || value == "running" || value == "draining"
}

func knownPollingState(value string) bool {
	switch value {
	case "starting", "polling", "idle", "backoff", "backpressured", "stopped":
		return true
	}
	return false
}

func add(value, delta uint64) (uint64, bool) {
	if value > maxSafeInteger || delta > maxSafeInteger-value {
		return 0, false
	}
	return value + delta, true
}

// Reported is one recovery, numbered in the order they ended.
type Reported struct {
	Sequence uint64
	Report
}
