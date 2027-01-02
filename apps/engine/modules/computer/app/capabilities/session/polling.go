package session

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Polling reads the polling observation of the current slot of exactly the
// given binding, under the admission. Inherited host pipe only: it changes no
// journal, proof, state or lifetime. A slot that is closing, startup
// uncertain or absent refuses with the Capability's refusal.
//
// The caller has already validated the request's wire shape and converted its
// samples. The samples are numeric helper reports only, never credentials,
// raw labels, URLs or an authority claim; nil means unobserved.
func (s *Capability[A]) Polling(ctx context.Context, params capabilityport.ConnectionPollingParams) (*clientport.ConnectorPolling, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil || !slot.observable(params.Binding) {
		return nil, workspace.Unavailable()
	}
	observed, err := s.observer.ObservePolling(ctx, clientport.ObservePollingParams[A]{
		Attachment: slot.attachment,
		Observation: clientport.ConnectorPollingObservation{
			Cycles:            params.Cycles,
			Errors:            params.Failures,
			LastSuccessMillis: params.LastSuccessMillis,
		},
	})
	if err != nil {
		return nil, err
	}
	return observed, nil
}
