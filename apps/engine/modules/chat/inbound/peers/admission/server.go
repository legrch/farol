// Package admission publishes the ordinary Chat current-owner callback seam.
// It is an in-process guard, not a wire endpoint or an admission/grant engine.
package admission

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
)

// TaskBinding is independent of app/domain and Computer/wire DTOs. A Computer
// infra/peer adapter explicitly maps it to its consumer-owned binding language.
// Only the actual owning admission supplies TaskEpoch and ParticipantID.
type TaskBinding struct {
	OwnerID, SessionID, TaskID string
	TaskEpoch                  uint64
	ParticipantID, TurnID      string
}

// Failure is a refusal of WithCurrent; its text is the code itself.
type Failure string

func (f Failure) Error() string {
	return string(f)
}

const (
	Invalid     = Failure(admission.Invalid)
	Unavailable = Failure(admission.Unavailable)
	Mismatch    = Failure(admission.Mismatch)
	Unsettled   = Failure(admission.Unsettled)
	Cancelled   = Failure(admission.Cancelled)
)

func failure(err error) error {
	var classified admission.Code
	if errors.As(err, &classified) {
		switch classified {
		case admission.Invalid, admission.Unavailable, admission.Mismatch,
			admission.Unsettled, admission.Cancelled:
			return Failure(classified)
		}
	}
	return Unavailable
}

// guard is what this contract asks of the owning admission.
type guard interface {
	WithCurrent(context.Context, func(*admission.TaskBinding) error) error
}

// Server is captured from one successful owning admission by trusted assembly.
// It has no body-ID lookup, latest-task lookup or method that creates authority.
// Reuse it throughout one Computer operation and its final disclosure.
type Server struct{ service guard }

func New(service guard) *Server {
	// A nil service must stay absent so that WithCurrent refuses it.
	if service == (*admission.Capability)(nil) {
		return &Server{}
	}
	return &Server{service: service}
}

// WithCurrent calls inspect once under the live Chat owner's no-IO gate. nil is
// absent; errors mean unavailable. Completion/revoke serializes with this entire
// callback, invalidates under Chat's gate, then releases it before Computer updates.
// Computer's native qualification precedes its AccessRepository gate, which
// precedes this gate. Neither callback can perform IO, mutation or reentrancy.
func (c *Server) WithCurrent(ctx context.Context, inspect func(*TaskBinding) error) error {
	if c == nil || c.service == nil || inspect == nil {
		return failure(admission.Invalid)
	}
	calls := 0
	var inspected error
	err := c.service.WithCurrent(ctx, func(binding *admission.TaskBinding) error {
		if calls++; calls != 1 {
			return admission.Unavailable
		}
		if binding == nil {
			inspected = inspect(nil)
			return inspected
		}
		out := TaskBinding{OwnerID: binding.OwnerID, SessionID: binding.SessionID,
			TaskID: binding.TaskID, TaskEpoch: binding.TaskEpoch,
			ParticipantID: binding.ParticipantID, TurnID: binding.TurnID}
		inspected = inspect(&out)
		return inspected
	})
	if inspected != nil {
		return inspected
	}
	if err != nil {
		return failure(err)
	}
	// Success is one completed inspection, whatever the owner reports.
	if calls != 1 {
		return failure(admission.Unavailable)
	}
	return nil
}
