package capability

import (
	"context"
)

// ConnectorOwner is the participant owner of one connector slot as seen by
// the slot's Close. Withdraw revokes the durable participant once;
// WithdrawOriginalStop consumes it under its original C7 Stop parent; Release
// ends liveness but keeps the participant for a later Open of the same
// connector generation; ConfirmOwnerStop records an acknowledged owner stop.
type ConnectorOwner interface {
	Withdraw(context.Context) error
	WithdrawOriginalStop(context.Context, string) error
	Release(context.Context) error
	ConfirmOwnerStop(context.Context) error
}
