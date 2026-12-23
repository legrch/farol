package resume

import "testing"

// claims is one operation slot.
type claims struct{ taken bool }

func (c *claims) Busy() bool { return c.taken }

func (c *claims) Claim() (func(), bool) {
	if c.taken {
		return nil, false
	}
	c.taken = true
	return func() { c.taken = false }, true
}

func TestTheSlotHoldClaimsTheConnectorsOperation(t *testing.T) {
	owner := &claims{}
	hold := Slot{Owner: owner}
	if hold.Held() {
		t.Fatal("held")
	}
	release, ok := hold.Hold()
	if !ok || !hold.Held() || !owner.taken {
		t.Fatal("not claimed")
	}
	if _, again := hold.Hold(); again {
		t.Fatal("it was given twice")
	}
	release()
	if hold.Held() {
		t.Fatal("it stayed held")
	}
}
