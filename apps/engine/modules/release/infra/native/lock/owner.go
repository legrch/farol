//go:build darwin || linux

package lock

import (
	"context"
	"os"
)

// StartOwned lends the original promotion and slot descriptions together.
// The synchronous start maps the duplicates to fd5 and fd9, communicates
// with that child only, and returns its complete EOF-sealed acknowledgement.
// Confirm must correlate the ACK and recheck the original process, closure,
// ready bytes and named route. Callbacks must honor the supplied context
// for all blocking I/O and may not reenter either owner. Send must finish
// the entire frame and close the channel, checking both errors before return.
//
// The child is blocked on fd6 until both original descriptions have passed
// post-callback verification and the parent has closed them. Failure never
// grants another start. The caller must defer Close on both original owners
// and close the continuation pipe without writing on every refusal.
func StartOwned(ctx context.Context, promotion *Lease, slot *Slot, expected Identity,
	start func(context.Context, *os.File, *os.File) ([]byte, error),
	confirm func(context.Context, []byte) ([]byte, error),
	send func(context.Context, []byte) error) error {
	if ctx == nil || promotion == nil || promotion.owner == nil || slot == nil || slot.lease.owner == nil || start == nil || confirm == nil || send == nil {
		return refusal("lock_input")
	}
	// The acquisition pin is immutable. The normal gated transfer below
	// revalidates the file and its name under the shared absolute bound.
	if expected != promotion.owner.filePin.identity() {
		return refusal("lock_input")
	}
	until := bound(ctx, promotion.owner.until)
	if slot.lease.owner.until.Before(until) {
		until = slot.lease.owner.until
	}
	effective, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	var frame []byte
	err := promotion.StartWithPromotion(effective, func(lease *os.File, _ Identity) error {
		return slot.StartWithSlot(effective, func(installation *os.File, _ Identity) error {
			ack, err := start(effective, lease, installation)
			if err != nil {
				return err
			}
			if effective.Err() != nil || len(ack) == 0 || len(ack) > 4096 {
				return refusal("lock_input")
			}
			next, err := confirm(effective, append([]byte(nil), ack...))
			if err != nil {
				return err
			}
			if len(next) == 0 || len(next) > 4096 {
				return refusal("lock_input")
			}
			frame = append([]byte(nil), next...)
			return effective.Err()
		})
	})
	if err != nil {
		return err
	}
	// Both gate callbacks have returned. Never unlock a shared description.
	if err = combine(promotion.Close(), slot.Close()); err != nil {
		return err
	}
	r := runner{ctx: effective, until: until, effected: true}
	if err = r.check(); err != nil {
		return r.result(err)
	}
	if err = send(effective, frame); err != nil {
		return r.result(&Failure{Code: "lock_callback", Internal: true, Uncertain: true, cause: err})
	}
	return r.result(nil)
}
