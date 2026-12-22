package repo

import (
	"context"
)

// OriginalStopValidator is the read-only pre-effect check that a connector
// Close under an original C7 Stop parent names the exact connector that parent
// recorded: parent, build, backend generation, runtime and connector
// generation, in that order.
type OriginalStopValidator interface {
	ValidateOriginalStopConnector(context.Context, string, string, string, string, string) error
}

// StopRestriction reports whether a durable original Stop is pending, which
// refuses an ordinary connector Close. An error is a refusal too.
type StopRestriction interface {
	StopRestricted(context.Context) (bool, error)
}
