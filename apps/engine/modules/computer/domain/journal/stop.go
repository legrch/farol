package journal

import (
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/observation"
)

// StopLedger is original prerequisite custody, not Computer authority. Native
// lifecycle, connector closure and the sole Settings writer retain their effects.
// No observation or duplicate request authorizes another dispatch.
const MaxStopEntries = 32

type StopPhase string

const (
	StopAdmissionIntent         StopPhase = "admission_intent"
	StopEffectIntent            StopPhase = "stop_intent"
	StopAcknowledged            StopPhase = "stop_ack"
	StoppedSettingsIntent       StopPhase = "settings_intent"
	StoppedSettingsAcknowledged StopPhase = "settings_ack"
	StopCleanupIntent           StopPhase = "cleanup_intent"
	StopCleanupAcknowledged     StopPhase = "cleanup_ack"
	StopComplete                StopPhase = "prerequisite_complete"
	StopRefusedBeforeDispatch   StopPhase = "refused_before_stop"
	StopUnresolved              StopPhase = "unresolved"
)

var ErrStopRefused = errors.New("COMPUTER_STOP_PREREQUISITE_REFUSED")

var ErrStopPending = errors.New("COMPUTER_STOP_PREREQUISITE_PENDING")

var ErrStopCapacity = errors.New("COMPUTER_STOP_PREREQUISITE_CAPACITY")

var ErrStopUnknown = errors.New("COMPUTER_STOP_PREREQUISITE_UNKNOWN")

type StopEntry struct {
	Request        StopRequest          `json:"request"`
	Phase          StopPhase            `json:"phase"`
	Closure        *StopClosure         `json:"closure,omitempty"`
	SettingsIntent *StopSettingsPlan    `json:"settingsIntent,omitempty"`
	SettingsAck    *StopSettingsReceipt `json:"settingsAck,omitempty"`
	CleanupAck     *StopCleanupReceipt  `json:"cleanupAck,omitempty"`
	Refusal        string               `json:"refusal,omitempty"`
	UnresolvedAt   StopPhase            `json:"unresolvedAt,omitempty"`
	Uncertainty    string               `json:"uncertainty,omitempty"`
}

func stopDecimal(s string, zero bool) bool {
	if s == "" || len(s) > 20 || (len(s) > 1 && s[0] == '0') || (!zero && s == "0") {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

func validStopRoot(root string) bool {
	// Share the migration's canonical path predicate without consulting a host.
	return observation.CanonicalPath(root)
}

func stopRank(p StopPhase) int {
	switch p {
	case StopAdmissionIntent:
		return 0
	case StopEffectIntent:
		return 1
	case StopAcknowledged:
		return 2
	case StoppedSettingsIntent:
		return 3
	case StoppedSettingsAcknowledged:
		return 4
	case StopCleanupIntent:
		return 5
	case StopCleanupAcknowledged:
		return 6
	case StopComplete:
		return 7
	default:
		return -1
	}
}

func (e StopEntry) Terminal() bool {
	return e.Phase == StopComplete || e.Phase == StopRefusedBeforeDispatch
}

func (e StopEntry) Valid() bool {
	if !ValidStopRequest(e.Request) {
		return false
	}
	r := e.Request
	phase := e.Phase
	if phase == StopUnresolved {
		if stopRank(e.UnresolvedAt) < 0 || e.UnresolvedAt == StopComplete {
			return false
		}
		switch e.Uncertainty {
		case "stop_unconfirmed", "settings_unconfirmed", "cleanup_unconfirmed", "context_changed":
		default:
			return false
		}
		phase = e.UnresolvedAt
	} else if e.UnresolvedAt != "" || e.Uncertainty != "" {
		return false
	}
	if phase == StopRefusedBeforeDispatch {
		return (e.Refusal == "cancelled_before_dispatch" || e.Refusal == "stop_intent_not_written") &&
			e.Closure == nil && e.SettingsIntent == nil && e.SettingsAck == nil && e.CleanupAck == nil
	}
	rank := stopRank(phase)
	if rank < 0 || e.Refusal != "" || (e.Closure != nil) != (rank >= 2) || (e.SettingsIntent != nil) != (rank >= 3) ||
		(e.SettingsAck != nil) != (rank >= 4) || (e.CleanupAck != nil) != (rank >= 6) {
		return false
	}
	if a := e.Closure; a != nil {
		if a.EffectID != r.StopEffectID || a.BackendGeneration != r.BackendGeneration || a.RuntimeID != r.RuntimeID ||
			!uuid.MatchString(a.LifecycleID) || !stopDecimal(a.StopRevision, false) || !stopDecimal(a.PreparationRevision, true) ||
			!uuid.MatchString(a.ClosureOperationID) || !digest.Valid(a.ClosureDigest) {
			return false
		}
	}
	if p := e.SettingsIntent; p != nil {
		rev, _ := strconv.ParseUint(r.ExpectedRevision, 10, 64)
		if rev == ^uint64(0) || p.EffectID != r.SettingsEffectID || p.ExpectedRevision != r.ExpectedRevision || p.ExpectedDigest != r.SettingsDigest ||
			p.NextRevision != strconv.FormatUint(rev+1, 10) || !digest.Valid(p.NextDigest) || p.NextDigest == p.ExpectedDigest ||
			p.ComputerGeneration != r.ComputerGeneration || p.ConnectorGeneration != r.ConnectorGeneration || p.ConsentDigest != r.ConsentDigest {
			return false
		}
	}
	if a := e.SettingsAck; a != nil {
		p := e.SettingsIntent
		if a.EffectID != p.EffectID || a.Revision != p.NextRevision || a.DocumentDigest != p.NextDigest || a.ComputerGeneration != p.ComputerGeneration ||
			a.ConnectorGeneration != p.ConnectorGeneration || a.ConsentDigest != p.ConsentDigest {
			return false
		}
	}
	if a := e.CleanupAck; a != nil {
		if a.EffectID != r.CleanupEffectID || a.BackendGeneration != r.BackendGeneration || a.RuntimeID != r.RuntimeID || !digest.Valid(a.Digest) {
			return false
		}
	}
	return true
}

func (e StopEntry) Clone() StopEntry {
	if e.Closure != nil {
		v := *e.Closure
		e.Closure = &v
	}
	if e.SettingsIntent != nil {
		v := *e.SettingsIntent
		e.SettingsIntent = &v
	}
	if e.SettingsAck != nil {
		v := *e.SettingsAck
		e.SettingsAck = &v
	}
	if e.CleanupAck != nil {
		v := *e.CleanupAck
		e.CleanupAck = &v
	}
	return e
}
