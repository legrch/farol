package session

import "testing"

func requirePanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal(name, "did not panic")
		}
	}()
	f()
}

func TestScopeRefusesUseAfterLeave(t *testing.T) {
	h := newHarness(t)
	scope := h.enter()
	scope.Leave()
	requirePanic(t, "current", func() { scope.Current() })
	requirePanic(t, "closed", func() { scope.Closed() })
	requirePanic(t, "second leave", scope.Leave)
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("a refused use released the admission again", enters, leaves)
	}
}

func TestScopeSlotMethodsNeedACurrentSlot(t *testing.T) {
	h := newHarness(t)
	scope := h.enter()
	defer scope.Leave()
	for name, f := range map[string]func(){
		"arm":    func() { scope.ArmStatusCheck("check") },
		"retire": scope.RetireCheck,
	} {
		requirePanic(t, name, f)
	}
}

func TestScopeStatusCheckStateTransitions(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	scope := h.enter()
	defer scope.Leave()
	slot := scope.Current()
	scope.ArmStatusCheck("check")
	scope.BindCheckParent("parent")
	if slot.ExpectedStatusCheckID() != "check" || slot.StatusCheckID() != "" || slot.StatusSendRecorded() || slot.CheckParentID() != "parent" {
		t.Fatal("armed")
	}
	scope.RecordStatusSend()
	scope.AcknowledgeStatusCheck()
	if !slot.StatusSendRecorded() || slot.StatusCheckID() != "check" {
		t.Fatal("acknowledged")
	}
	scope.ArmStatusCheck("newer")
	if slot.ExpectedStatusCheckID() != "newer" || slot.StatusCheckID() != "" || slot.StatusSendRecorded() {
		t.Fatal("re-armed")
	}
	scope.RecordStatusSend()
	scope.ResetStatusCheck()
	if slot.ExpectedStatusCheckID() != "" || slot.StatusCheckID() != "" || slot.StatusSendRecorded() || slot.CheckParentID() != "parent" {
		t.Fatal("bootstrap reset")
	}
	scope.ArmStatusCheck("check")
	scope.AcknowledgeStatusCheck()
	scope.RetireCheck()
	if slot.ExpectedStatusCheckID() != "" || slot.StatusCheckID() != "" || slot.StatusSendRecorded() || slot.CheckParentID() != "" {
		t.Fatal("retired")
	}
}

func TestScopeReadsTheKeptClosedOrigin(t *testing.T) {
	h := newHarness(t)
	scope := h.enter()
	if _, kept := scope.Closed(); kept {
		t.Fatal("fresh service has a closed origin")
	}
	scope.Leave()
	h.open("first")
	if _, err := h.close("close", func(c *CloseCommand) { c.Ordinary, c.OwnerStop = false, true }); err != nil {
		t.Fatal(err)
	}
	scope = h.enter()
	defer scope.Leave()
	origin, kept := scope.Closed()
	if !kept || !origin.OwnerStopped || origin.Consumed || !scope.SameClosed(origin) || origin.Attachment.name != "first" {
		t.Fatal("closed origin", origin)
	}
	origin.Consumed = true
	if current, _ := scope.Closed(); current.Consumed {
		t.Fatal("the origin read is not a copy")
	}
}

func TestScopeSameClosedDistinguishesCloses(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("first-close", nil); err != nil {
		t.Fatal(err)
	}
	scope := h.enter()
	first, _ := scope.Closed()
	scope.Leave()
	h.open("second")
	if _, err := h.close("second-close", nil); err != nil {
		t.Fatal(err)
	}
	scope = h.enter()
	defer scope.Leave()
	if scope.SameClosed(first) {
		t.Fatal("a later Close kept the earlier origin's identity")
	}
}

func TestScopeRenewalIsJoinedByClose(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	cancel, done := FixtureOf(h.service).Renewal()
	if cancel == nil || done == nil {
		t.Fatal("renewal not started")
	}
	select {
	case <-done:
		t.Fatal("renewal ended before Close")
	default:
	}
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("Close returned before the renewal join")
	}
}
