package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	admissionapi "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
)

// ReadIntent captures one actual live bare read admission minted by this Facade.
// It carries no wire IDs or app/domain DTOs on its public surface. Computer keeps
// Current through final disclosure; promotion retains that exact owning handle.
type ReadIntent struct {
	facade  *Server
	actual  capability.ReadTurn
	current *admissionapi.Server
}

func (f *Server) AdmitReadIntent(ctx context.Context, binding Binding, digest string) (*ReadIntent, error) {
	if f == nil || f.service == nil {
		return nil, failure(domain.ErrLifecycleInvalid)
	}
	h, err := f.service.Admit(ctx, toBinding(binding), digest)
	if err != nil {
		return nil, failure(err)
	}
	s, err := admission.New(h)
	if err != nil {
		return nil, failure(err)
	}
	return &ReadIntent{facade: f, actual: h, current: admissionapi.New(s)}, nil
}

// Current returns the once-captured public admission guard, not a new owner.
func (r *ReadIntent) Current() (*admissionapi.Server, error) {
	if r == nil || r.facade == nil || r.actual == nil || r.current == nil {
		return nil, failure(domain.ErrLifecycleInvalid)
	}
	return r.current, nil
}

func (f *Server) WithdrawReadIntent(ctx context.Context, r *ReadIntent) error {
	if f == nil || f.service == nil || r == nil || r.facade != f || r.actual == nil {
		return failure(domain.ErrLifecycleInvalid)
	}
	return failure(r.actual.Withdraw(ctx))
}

// Admission captures the existing current-owner projection from THIS handle.
// It neither admits work nor supplies Computer's separate permissions/leases.
func (h *Handle) Admission() (*admissionapi.Server, error) {
	if h == nil || h.current == nil {
		return nil, failure(domain.ErrLifecycleInvalid)
	}
	service, err := admission.New(h.source)
	if err != nil {
		return nil, failure(domain.ErrLifecycleUnavailable)
	}
	return admissionapi.New(service), nil
}
