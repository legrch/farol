package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

// ConnectorHealthQuery carries detached observations, never authority or
// trusted owner-stop, recovery or reconnecting state. A nil Snapshot is an
// unobserved snapshot.
type ConnectorHealthQuery struct {
	ExpectedInstanceID string
	Snapshot           *connection.Sample
}

// ConnectorHealth is a detached presentation value. Recent transport does not
// establish an attachment, owner-command success or permission to retry.
type ConnectorHealth struct {
	State                      string
	Reason                     string
	ObservedAtMillis           *uint64
	ValidUntilMillis           *uint64
	LastPollSuccessMillis      *uint64
	LastResponseAcceptedMillis *uint64
	NextRetryMillis            *uint64
	LocalReady                 bool
}

// ConnectorPollingQuery carries numeric helper reports only, never
// credentials, raw labels, URLs or an authority claim. Nil means unobserved.
type ConnectorPollingQuery struct {
	Cycles            *uint64
	Errors            *uint64
	LastSuccessMillis *uint64
}

// ConnectorPolling is a detached diagnostic observation. Recent means the
// helper reports a recent poll, never an external call or permission to retry.
type ConnectorPolling struct {
	State            string
	ObservedAtMillis uint64
	Cycles           *uint64
	Errors           *uint64
	AgeSeconds       *uint64
}

// ConnectorObserver asks one slot's participant owner, reached through the
// slot's attachment A, for a detached observation. None of them publishes
// authority, renews approval, verifies a connector or changes an unknown
// effect or its lifetime. The caller holds the connector admission.
//
// ObserveOwnerStoppedHealth reads only the original retired owner of a
// closed slot; the owner refuses it unless that owner confirmed the stop and
// expectedInstanceID is its own host runtime. A closed origin whose
// attachment holds no owner is refused with the Service's refusal.
type ConnectorObserver[A any] interface {
	ObserveHealth(context.Context, A, ConnectorHealthQuery) (*ConnectorHealth, error)
	ObserveOwnerStoppedHealth(ctx context.Context, attachment A, expectedInstanceID string) (*ConnectorHealth, error)
	ObservePolling(context.Context, A, ConnectorPollingQuery) (*ConnectorPolling, error)
}
