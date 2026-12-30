package publication

import "testing"

type attachmentGate struct {
	Gate
	beforeUnlock func()
}

func (g attachmentGate) Unlock() {
	g.beforeUnlock()
	g.Gate.Unlock()
}

func TestAttachAndDetachKeepOneRenewal(t *testing.T) {
	h := newHarness(t)
	session := Session[*Renewals]{Publications: h.svc, Slot: func(slot *Renewals) *Renewals { return slot }}
	older, newer := &Renewals{Built: &Renewal{}}, &Renewals{Built: &Renewal{}}
	recorded := false
	h.svc.state = attachmentGate{&h.state, func() {
		recorded = mutexHeld(&h.state) && h.svc.renewal == older.Built && older.Renewal == older.Built
	}}
	session.AttachRenewal(older)
	h.svc.state = &h.state
	if !recorded {
		t.Fatal("attach")
	}
	session.AttachRenewal(newer)
	session.DetachRenewal(older)
	if h.svc.renewal != newer.Built || newer.Renewal != newer.Built {
		t.Fatal("a stale slot detached a newer renewal")
	}
	session.DetachRenewal(newer)
	if h.svc.renewal != nil {
		t.Fatal("detach")
	}
	session.AttachRenewal(older)
	older.Built = nil
	session.AttachRenewal(older)
	if h.svc.renewal != nil || older.Renewal != nil {
		t.Fatal("a nil renewal did not detach")
	}
}
