package conversation

import (
	"context"

	admissionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/admission"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/admission"
)

// ReadIntent captures one actual live bare read admission minted by this Facade.
// It carries no wire IDs or app/domain DTOs on its public surface. Computer keeps
// Current through final disclosure; promotion retains that exact owning handle.
type ReadIntent struct {
	facade  *Facade
	actual  *lifecycle.Handle
	current *admission.Current
}

func (f *Facade) AdmitReadIntent(ctx context.Context, binding Binding, digest string) (*ReadIntent, error) {
	if f == nil || f.service == nil {
		return nil, failure(lifecycle.Invalid)
	}
	admitted, err := f.service.Admit(ctx, lifecycle.AdmitCommand{Binding: toBinding(binding), Digest: digest})
	if err != nil {
		return nil, failure(err)
	}
	h := admitted.Admission
	s, err := admissionsvc.New(h)
	if err != nil {
		return nil, failure(err)
	}
	return &ReadIntent{facade: f, actual: h, current: admission.New(s)}, nil
}

// Current returns the once-captured public admission guard, not a new owner.
func (r *ReadIntent) Current() (*admission.Current, error) {
	if r == nil || r.facade == nil || r.actual == nil || r.current == nil {
		return nil, failure(lifecycle.Invalid)
	}
	return r.current, nil
}

func (f *Facade) PromoteReadIntent(ctx context.Context, r *ReadIntent, input Input) (*Handle, error) {
	if f == nil || f.service == nil || r == nil || r.facade != f || r.actual == nil {
		return nil, failure(lifecycle.Invalid)
	}
	promoted, err := f.service.PromoteConversation(ctx, lifecycle.PromoteConversationCommand{Admission: r.actual, Input: toInput(input)})
	if err != nil {
		return nil, failure(err)
	}
	return &Handle{facade: f, current: promoted.Conversation}, nil
}

func (f *Facade) WithdrawReadIntent(ctx context.Context, r *ReadIntent) error {
	if f == nil || f.service == nil || r == nil || r.facade != f || r.actual == nil {
		return failure(lifecycle.Invalid)
	}
	_, err := f.service.WithdrawReadIntent(ctx, lifecycle.WithdrawReadIntentCommand{Admission: r.actual})
	return failure(err)
}

// Admission captures the existing current-owner projection from THIS handle.
// It neither admits work nor supplies Computer's separate permissions/leases.
func (h *Handle) Admission() (*admission.Current, error) {
	if h == nil || h.current == nil {
		return nil, failure(lifecycle.Invalid)
	}
	service, err := admissionsvc.New(h.current.AdmissionOwner())
	if err != nil {
		return nil, failure(lifecycle.Unavailable)
	}
	return admission.New(service), nil
}
