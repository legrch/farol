package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// PollingQuery asks for the polling observation of the slot Binding names. The
// caller has already validated the request's wire shape and converted its
// samples. The samples are numeric helper reports only, never credentials,
// raw labels, URLs or an authority claim; nil means unobserved.
type PollingQuery struct {
	Binding                           wire.Binding
	Cycles, Errors, LastSuccessMillis *uint64
}

// PollingResult is a detached diagnostic observation. Recent means the helper
// reports a recent poll, never an external call or permission to retry.
type PollingResult struct {
	State                      string
	ObservedAtMillis           uint64
	Cycles, Errors, AgeSeconds *uint64
}

// Counters lends the local polling query to Connect.
type Counters struct {
	Sessions interface {
		Polling(context.Context, PollingQuery) (*PollingResult, error)
	}
}

// ReadPolling reads a local Connect sample on the same slot as Polling.
func (s Counters) ReadPolling(ctx context.Context, binding wire.Binding, sample *tunnel.Polling) (string, uint64, error) {
	read, err := s.Sessions.Polling(ctx, PollingQuery{Binding: binding, Cycles: sample.Cycles, Errors: sample.Errors, LastSuccessMillis: sample.LastSuccessMillis})
	if err != nil {
		return "", 0, err
	}
	return read.State, read.ObservedAtMillis, nil
}

// Polling reads the polling observation of the current slot of exactly the
// given binding, under the admission. Inherited host pipe only: it changes no
// journal, proof, state or lifetime. A slot that is closing, startup
// uncertain or absent refuses with the Service's refusal.
func (s *Service[A]) Polling(ctx context.Context, q PollingQuery) (*PollingResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil || !slot.observable(q.Binding) {
		return nil, s.unavailable()
	}
	observed, err := s.observer.ObservePolling(ctx, slot.attachment, client.ConnectorPollingQuery{Cycles: q.Cycles, Errors: q.Errors, LastSuccessMillis: q.LastSuccessMillis})
	if err != nil {
		return nil, err
	}
	return &PollingResult{State: observed.State, ObservedAtMillis: observed.ObservedAtMillis, Cycles: observed.Cycles, Errors: observed.Errors, AgeSeconds: observed.AgeSeconds}, nil
}
