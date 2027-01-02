// Package admission publishes the ordinary Chat current-owner callback seam.
// It is an in-process guard, not a wire endpoint or an admission/grant engine.
package admission

import (
	"context"
	"errors"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
)

// TaskBinding is independent of app/domain and Computer/wire DTOs. A Computer
// infra/peer adapter explicitly maps it to its consumer-owned binding language.
// Only the actual owning admission supplies TaskEpoch and ParticipantID.
type TaskBinding struct {
	OwnerID       string
	SessionID     string
	TaskID        string
	TaskEpoch     uint64
	ParticipantID string
	TurnID        string
}

// Failure is a refusal of WithCurrent; its text is the code itself.
type Failure string

func (f Failure) Error() string {
	return string(f)
}

const (
	Invalid     = Failure(admissioncap.Invalid)
	Unavailable = Failure(admissioncap.Unavailable)
	Mismatch    = Failure(admissioncap.Mismatch)
	Unsettled   = Failure(admissioncap.Unsettled)
	Cancelled   = Failure(admissioncap.Cancelled)
)

func failure(err error) error {
	var classified admissioncap.Code
	if errors.As(err, &classified) {
		switch classified {
		case admissioncap.Invalid, admissioncap.Unavailable, admissioncap.Mismatch,
			admissioncap.Unsettled, admissioncap.Cancelled:
			return Failure(classified)
		}
	}
	return Unavailable
}

// guard is what this contract asks of the owning admission.
type guard interface {
	WithCurrent(context.Context, func(*admissioncap.TaskBinding) error) error
}

// Server is captured from one successful owning admission by trusted assembly.
// It has no body-ID lookup, latest-task lookup or method that creates authority.
// Reuse it throughout one Computer operation and its final disclosure.
type Server struct {
	service guard
}

func New(service guard) *Server {
	// A nil service must stay absent so that WithCurrent refuses it.
	if service == (*admissioncap.Capability)(nil) {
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
		return failure(admissioncap.Invalid)
	}
	calls := 0
	var inspected error
	err := c.service.WithCurrent(ctx, func(binding *admissioncap.TaskBinding) error {
		if calls++; calls != 1 {
			return admissioncap.Unavailable
		}
		if binding == nil {
			inspected = inspect(nil)
			return inspected
		}
		out := TaskBinding{
			OwnerID:       binding.OwnerID,
			SessionID:     binding.SessionID,
			TaskID:        binding.TaskID,
			TaskEpoch:     binding.TaskEpoch,
			ParticipantID: binding.ParticipantID,
			TurnID:        binding.TurnID,
		}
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
		return failure(admissioncap.Unavailable)
	}
	return nil
}
