package conversation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	admissioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/admission"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	admissionpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
)

// ReadIntent captures one actual live bare read admission minted by this Facade.
// It carries no wire IDs or app/domain DTOs on its public surface. Computer keeps
// Current through final disclosure; promotion retains that exact owning handle.
type ReadIntent struct {
	facade  *Server
	actual  capabilityport.ReadTurn
	current *admissionpeer.Server
}

func (f *Server) AdmitReadIntent(ctx context.Context, binding Binding, digest string) (*ReadIntent, error) {
	if f == nil || f.service == nil {
		return nil, failure(domain.ErrLifecycleInvalid)
	}
	h, err := f.service.Admit(ctx, capabilityport.AdmitParams{
		Binding: toBinding(binding),
		Digest:  digest,
	})
	if err != nil {
		return nil, failure(err)
	}
	s, err := admissioncap.New(h)
	if err != nil {
		return nil, failure(err)
	}
	return &ReadIntent{
		facade:  f,
		actual:  h,
		current: admissionpeer.New(s),
	}, nil
}

// Current returns the once-captured public admission guard, not a new owner.
func (r *ReadIntent) Current() (*admissionpeer.Server, error) {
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
