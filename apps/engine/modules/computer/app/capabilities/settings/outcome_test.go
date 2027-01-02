package settings

import "testing"

// A write that failed is refused only where nothing can have taken effect.
func TestAFailedWriteIsUnknownOnceItWasAttempted(t *testing.T) {
	s, _ := open(t, verified(t))
	for attempted, status := range map[bool]Status{
		false: Refused,
		true:  Unknown,
	} {
		outcome(t, (&saving{
			s:         s,
			attempted: attempted,
		}).failed(codeWriteFailed), status, codeWriteFailed)
	}
}

// A save that was answered over a failed withdrawal says so, and keeps saying it.
func TestASavedWriteSaysWhatTheWithdrawalCameTo(t *testing.T) {
	for held, status := range map[string]Status{
		codeHeld:   Done,
		codeServed: Unknown,
	} {
		s, _ := open(t, verified(t))
		one := &saving{
			s:    s,
			ctx:  t.Context(),
			held: held,
		}
		outcome(t, one.answer(nil), status, held)
		if !one.written || s.holding != held {
			t.Error(held, one.written, s.holding)
		}
	}
}
