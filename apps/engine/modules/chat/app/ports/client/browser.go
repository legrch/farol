// Package client declares what Chat's application asks of the world outside the
// module: browser, model catalogue, account owners, provider transport,
// credentials, clocks, digesters and native profiles. These are application
// values, not independently authored Desktop wire schemas.
package client

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// ErrPageGone ends a wait for the page: the pipe to the desktop ended, so no
// answer can come. It says nothing about what the page did.
var ErrPageGone = errors.New("the page the desktop drives is gone")

// ErrNotHandedOut refuses a command that no desktop was given and none can be
// given any more, so it had no effect. An error that also is ErrPageGone is
// proven by this one.
var ErrNotHandedOut = errors.New("the command was not handed to a desktop")

type PrepareRequest struct {
	Target         conversation.Target
	Lease          turn.Reservation
	DeadlineMillis uint64
}

type Readiness string

const (
	Ready          Readiness = "ready"
	SignInRequired Readiness = "sign-in-required"
	OwnerRequired  Readiness = "awaiting-owner"
	Unavailable    Readiness = "unavailable"
)

type PrepareResponse struct {
	Saved     bool
	Readiness Readiness
	Binding   turn.Binding
	Code      string
}

// Prompt is transient Send input, never an Activity or journal field.
// Desktop checks the exact binding and inserted bytes before its one Send.
type SendRequest struct {
	Verification   browser.SendVerification
	Binding        turn.Binding
	IntentDigest   string
	Prompt         string
	DeadlineMillis uint64
}

type SendStatus string

const (
	Submitted   SendStatus = "submitted"
	NotSent     SendStatus = "not-sent"
	SendUnknown SendStatus = "unknown"
)

type SendResponse struct {
	VerificationID string
	Binding        turn.Binding
	Status         SendStatus
	Code           string
}

type CancelRequest struct {
	Binding        turn.Binding
	DeadlineMillis uint64
}

type CancelStatus string

const (
	CancelRequested CancelStatus = "requested"
	CancelConfirmed CancelStatus = "confirmed-terminal"
	AlreadyTerminal CancelStatus = "already-terminal"
	CancelUnknown   CancelStatus = "unknown"
)

type CancelResponse struct {
	Binding turn.Binding
	Status  CancelStatus
	Code    string
}

// Prepared cleanup is tied to the lease even when no document was bound.
type DisposeRequest struct {
	Lease          turn.Reservation
	DeadlineMillis uint64
}

type DisposeResponse struct {
	Lease     turn.Reservation
	Confirmed bool
	Code      string
}

// Browser is implemented by Desktop through Core's generated bridge after K0.
// It has no arbitrary script, eval, URL navigation, cookie or storage capability.
// Every successful call returns a nonnil response; every error a nil response.
// Observe is bounded/read-only. Lost Send replies are never permission to resend.
// The adapter must enforce size, sequence, exact binding and deadline bounds at IO.
type Browser interface {
	Prepare(PrepareRequest) (*PrepareResponse, error)
	// VerifySend proves the page, selection and intent that one Send is bound to.
	VerifySend(browser.VerifySendRequest) (*browser.SendVerification, error)
	Send(SendRequest) (*SendResponse, error)
	Observe(browser.ObserveRequest) (*browser.ObserveResponse, error)
	Cancel(CancelRequest) (*CancelResponse, error)
	Dispose(DisposeRequest) (*DisposeResponse, error)
}
