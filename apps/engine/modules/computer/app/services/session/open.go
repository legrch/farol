package session

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// OpenCommand opens the backend lifetime's connector slot. The caller has
// already validated the request's wire shape; the caller supplies exact
// acknowledged Settings provenance, never workspaces, capabilities or
// execution IDs. Challenge and LifecycleRoot are absent when nil; a lifecycle
// root needs a challenge. RecoveryFrom names the closed slot an automatic
// recovery Open replaces.
type OpenCommand struct {
	OperationID         string
	Publication         wire.Publication
	RuntimeID           string
	ConnectorGeneration string
	LaunchDigest        string
	Challenge           *string
	LifecycleRoot       *string
	RecoveryFrom        *wire.Binding
}

// OpenResult is what the opened slot reports.
type OpenResult struct {
	Opened connector.Opened
}

// Open opens the one connector slot of this backend lifetime.
//
// Before the first possible participant publication every failure is a
// refusal, told as Unpublished: the admitted attempt first retires the
// closed origin's owner stop presentation and consumes a recovery origin,
// even when it is refused; a refusal before the operation claim consumes
// neither the claim nor the attempt window, and every later one has consumed
// both. The slot is installed before the publication. Every failure after it
// is unknown (connector.AfterPublication), keeps its cause, closes the
// slot's guard and leaves the slot installed with its startup uncertain, so
// its Close or Shutdown settles it and nothing is ever republished.
//
// The PublicationGate is taken after the approval refresh, which takes it
// itself, and held to return; a recovery reservation is released inside it.
func (s *Service[A]) Open(ctx context.Context, cmd OpenCommand) (*OpenResult, error) {
	// Set right before the first possible publication, and never cleared.
	published := false
	opened, err := s.open(ctx, cmd, &published)
	if err != nil && !published {
		return nil, &Unpublished{cause: err}
	}
	return opened, err
}

// Open attempts are bounded per recent window so a launch storm cannot drain
// the finite pools behind them. Those pools remain: each Open and each Close
// claims one ingress operation ID that stays claimed for the backend lifetime
// (no count bound, never evicted; a durable record is deferred). Reconnects of
// one connector generation reuse one durable participant; a new generation or
// backend lifetime admits one more, bounded by the access Store.
const (
	OpenBurst  = 32
	OpenWindow = 10 * time.Minute
)

// shaped reports a command within the limits of the values it names. A
// lifecycle root has none: the codec judges it.
func (c OpenCommand) shaped() bool {
	return c.Publication.Valid() && wire.ValidID(c.RuntimeID) && wire.ValidDecimal(c.ConnectorGeneration) &&
		connector.ValidDigest(c.LaunchDigest) && (c.Challenge == nil || connector.ValidDigest(*c.Challenge)) &&
		(c.RecoveryFrom == nil || c.RecoveryFrom.Valid())
}

// Unpublished is the failure of an Open which published nothing: every one
// before the first possible participant publication, and no other. It says
// nothing of an earlier Open, whose slot may be what refused this one.
type Unpublished struct{ cause error }

func (e *Unpublished) Error() string { return e.cause.Error() }

func (e *Unpublished) Unwrap() error { return e.cause }

// Limited refuses an Open for the number made within OpenWindow: only time
// helps, and Until is when the next one is admitted.
type Limited struct {
	Until time.Time
	cause error
}

func (e *Limited) Error() string { return e.cause.Error() }

func (e *Limited) Unwrap() error { return e.cause }

// Code is the code of the refusal, which its cause does not have.
func (e *Limited) Code() string { return capability.CodeStartLimit }

func (s *Service[A]) open(ctx context.Context, cmd OpenCommand, published *bool) (*OpenResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	// Any new admission attempt retires the prior negative presentation, even
	// when this attempt is refused before publication.
	if s.closed != nil {
		s.closed.OwnerStopped = false
	}
	origin, err := s.consumeRecovery(cmd)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || s.lifetime.Err() != nil || s.current != nil {
		return nil, s.unavailable()
	}
	if !s.openAttemptAvailable() {
		return nil, &Limited{Until: s.reopens(), cause: s.unavailable()}
	}
	if s.home.Composition().Foreign {
		return nil, s.unavailable()
	}
	if cmd.LifecycleRoot != nil && (cmd.Challenge == nil || !s.codec.ValidLifecycleRoot(*cmd.LifecycleRoot)) {
		return nil, s.unavailable()
	}
	if err = s.root.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	s.recentOpens = append(s.recentOpens, s.clock.Now())
	// A genuinely new Open may follow long idle or a confirmed Close. Join the
	// same standing Settings consent before acquiring the publication gate;
	// the refresh takes that gate itself. Exact publication is checked again.
	if err = s.settings.SettingsCurrent(ctx, cmd.Publication); err != nil {
		return nil, err
	}
	if err = s.settings.RefreshApproval(ctx); err != nil {
		return nil, err
	}
	var result *OpenResult
	err = s.gate.HoldPublication(func() error {
		var err error
		result, err = s.publish(ctx, cmd, origin, published)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
