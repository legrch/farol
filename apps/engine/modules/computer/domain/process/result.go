package process

import (
	"bytes"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Completion is the owning service's complete bounded execution result. Its state
// may be Terminal (cohort confirmed) or Exited (supervisor exited, descendant
// cleanup unverified). These facts must never be conflated. Its original
// correlation is not current READ authority, liveness proof, or permission to
// restore, restart, renew admission, or retry an operation.
type Completion struct {
	Scope       ConnectorScope
	Intent      Intent
	Observation Observation
}

// Identifier accepts one bounded opaque identifier.
func Identifier(v string) bool {
	if len(v) < 1 || len(v) > 160 {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:-", c)) {
			return false
		}
	}
	return true
}

// Clone copies every mutable value, including the exit-code pointer.
func (v Completion) Clone() Completion {
	v.Observation.Stdout = bytes.Clone(v.Observation.Stdout)
	v.Observation.Stderr = bytes.Clone(v.Observation.Stderr)
	if v.Observation.ExitCode != nil {
		code := *v.Observation.ExitCode
		v.Observation.ExitCode = &code
	}
	return v
}

// Valid is pure value validation. It consults no clock, host, filesystem,
// current owner, workspace, or admission and grants no authority.
func (v Completion) Valid() bool {
	s, i, o := v.Scope, v.Intent, v.Observation
	h, b, seal := s.Host, i.Binding, i.Seal
	boundedID := func(v string, max int) bool { return len(v) <= max && Identifier(v) }
	nanos := i.Deadline.UnixNano()
	if s.ConnectionID != "" && !Identifier(s.ConnectionID) || !Identifier(s.OwnerID) || !Identifier(s.ComputerID) || !boundedID(s.CallID, 120) ||
		!h.Client.Valid() || !Identifier(h.ProfileID) || !boundedID(h.BackendGeneration, 120) || !boundedID(h.BuildID, 120) ||
		!boundedID(h.RuntimeID, 120) || !digest.Valid(h.LaunchDigest) || h.ConnectorGeneration == 0 ||
		!Identifier(i.OperationID) || b.OwnerID != s.OwnerID || !Identifier(b.OwnerID) ||
		!boundedID(b.SessionID, 120) || !boundedID(b.TaskID, 120) || !boundedID(b.ParticipantID, 120) || !boundedID(b.TurnID, 120) ||
		!seal.Recordable() || nanos <= 0 || !time.Unix(0, nanos).Equal(i.Deadline) {
		return false
	}
	// Full has always used the engine watchdog. A legacy unsupervised
	// terminal cannot settle a Full reservation.
	if seal.Full && o.Supervisor != SupervisorExited {
		return false
	}
	if o.StdoutDropped > MaximumPosition-MaximumOutput || o.StderrDropped > MaximumPosition-MaximumOutput ||
		!seal.Full && (o.StdoutDropped != 0 || o.StderrDropped != 0) {
		return false
	}
	if !Identifier(o.Handle) || o.Root != RootExited || !o.Waited ||
		o.Completed() == Unknown ||
		(o.Supervisor != "" && o.Supervisor != SupervisorExited) ||
		o.StdoutOffset != 0 || o.StderrOffset != 0 || len(o.Stdout) > MaximumOutput || len(o.Stderr) > MaximumOutput ||
		len(o.Stdout)+len(o.Stderr) > MaximumOutput || o.StdoutNext != uint64(len(o.Stdout)) || o.StderrNext != uint64(len(o.Stderr)) ||
		o.StdoutBytes != o.StdoutNext || o.StderrBytes != o.StderrNext {
		return false
	}
	return o.ExitCode != nil && *o.ExitCode >= 0 && *o.ExitCode <= 255 && o.ExitSignal == 0 ||
		o.ExitCode == nil && o.ExitSignal > 0 && o.ExitSignal <= 128
}

// State classifies a validated retained value without native IO/authority.
func (v Completion) State() State {
	if !v.Valid() {
		return Unknown
	}
	return v.Observation.Completed()
}

// Recordable validates the seal shared by a reservation and its terminal result.
func (s Seal) Recordable() bool {
	if !s.Valid() || len(s.WorkspaceID) > 120 {
		return false
	}
	if s.Full {
		return true
	}
	counter := func(v string) bool {
		n, err := strconv.ParseUint(v, 10, 64)
		return err == nil && strconv.FormatUint(n, 10) == v
	}
	path := func(v string) bool {
		if len(v) > 4096 || !authority.CanonicalPath(v) || v == "/" || strings.Contains(v, "\\") {
			return false
		}
		parts := strings.Split(v[1:], "/")
		if len(parts) > 256 {
			return false
		}
		for _, part := range parts {
			if len(part) > 255 {
				return false
			}
			for _, c := range part {
				if c < 32 || c == 127 {
					return false
				}
			}
		}
		return true
	}
	return path(s.Root) && path(s.Cwd) && authority.Within(s.Root, s.Cwd) && counter(s.RootIdentity.Device) && counter(s.RootIdentity.Inode)
}
