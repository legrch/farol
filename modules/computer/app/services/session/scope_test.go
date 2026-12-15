package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/connector"
)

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
	requirePanic(t, "install", func() { scope.InstallSlot(SlotSpec[parts]{}) })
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
		"attach":    func() { scope.Attach(parts{}) },
		"transport": func() { scope.AttachTransport(nil) },
		"opened":    func() { scope.RecordOpened(connector.Opened{}) },
		"launch":    func() { scope.RecordLaunch("f", "d") },
		"started":   scope.MarkStarted,
		"renewal":   func() { scope.StartRenewal(func(context.Context) {}) },
		"arm":       func() { scope.ArmStatusCheck("check") },
		"retire":    scope.RetireCheck,
	} {
		requirePanic(t, name, f)
	}
}

func TestScopeBuildsTheSlotAnOpenReports(t *testing.T) {
	h := newHarness(t)
	scope := h.enter()
	defer scope.Leave()
	if scope.Lifetime() != h.lifetime || scope.Current() != nil {
		t.Fatal("fresh scope")
	}
	slot := scope.InstallSlot(SlotSpec[parts]{Guard: guardDouble{h.calls}, Host: hostOf("runtime"), Publication: connector.Publication{Fence: "9"},
		Owner: h.owner, ChallengeDigest: "challenge", Attachment: parts{"first"}})
	if scope.Current() != slot || !slot.StartupUncertain() || slot.Closing() || slot.Transport() != nil || slot.ChallengeDigest() != "challenge" ||
		slot.Host() != hostOf("runtime") || slot.Publication().Fence != "9" || slot.Attachment().name != "first" {
		t.Fatal("installed slot", slot)
	}
	scope.Attach(parts{"routed"})
	scope.AttachTransport(h.transport)
	scope.RecordOpened(connector.Opened{Endpoint: h.transport.endpoint, AdmissionOperationID: "open"})
	scope.RecordLaunch("launch.json", "digest")
	scope.MarkStarted()
	opened := slot.Opened()
	if slot.Attachment().name != "routed" || slot.Transport() != h.transport || slot.StartupUncertain() ||
		opened.AdmissionOperationID != "open" || *opened.LaunchFile != "launch.json" || *opened.LaunchSHA256 != "digest" {
		t.Fatal("built slot", opened)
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

// Attempts are bounded per window, not per lifetime; a clock that moved
// backwards keeps an attempt inside the window.
func TestScopeBoundsOpenAttemptsPerWindow(t *testing.T) {
	h := newHarness(t)
	scope := h.enter()
	defer scope.Leave()
	for range OpenBurst {
		if !scope.OpenAttemptAvailable() {
			t.Fatal("refused inside the allowance")
		}
		scope.RecordOpenAttempt()
	}
	if scope.OpenAttemptAvailable() {
		t.Fatal("burst beyond the allowance admitted")
	}
	start := h.clock.now
	h.clock.now = start.Add(-OpenWindow)
	if scope.OpenAttemptAvailable() {
		t.Fatal("a clock moved backwards widened the window")
	}
	h.clock.now = start.Add(OpenWindow)
	if !scope.OpenAttemptAvailable() || FixtureOf(h.service).RecentOpens() != 0 {
		t.Fatal("attempts outside the window were kept")
	}
}

func TestScopeClosedOriginIsConsumedOnceAndForgotten(t *testing.T) {
	h := newHarness(t)
	scope := h.enter()
	if _, kept := scope.Closed(); kept {
		t.Fatal("fresh service has a closed origin")
	}
	if _, ok := scope.ConsumeRecovery(); ok {
		t.Fatal("consumed a missing origin")
	}
	scope.RetireOwnerStopPresentation()
	scope.Leave()
	h.open("first")
	if _, err := h.close("close", func(c *CloseCommand) { c.Ordinary, c.OwnerStop = false, true }); err != nil {
		t.Fatal(err)
	}
	scope = h.enter()
	defer scope.Leave()
	origin, kept := scope.Closed()
	if !kept || !origin.OwnerStopped || !scope.SameClosed(origin) {
		t.Fatal("closed origin", origin)
	}
	scope.RetireOwnerStopPresentation()
	if current, _ := scope.Closed(); current.OwnerStopped || !current.Retired {
		t.Fatal("presentation not retired", current)
	}
	consumed, ok := scope.ConsumeRecovery()
	if !ok || !consumed.Consumed || !scope.SameClosed(consumed) {
		t.Fatal("first consume", consumed)
	}
	if _, ok := scope.ConsumeRecovery(); ok {
		t.Fatal("origin consumed twice")
	}
	scope.ForgetClosed()
	if _, kept := scope.Closed(); kept || scope.SameClosed(origin) {
		t.Fatal("origin kept after forget")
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

func TestScopeRetainedParticipantRevocationIsRecordedOnce(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	scope := h.enter()
	defer scope.Leave()
	r, ok := scope.Retained()
	if !ok || r.Seal.ParticipantID != "participant-first" || r.Generation != "7" || scope.RetainedRevocationUnknown() {
		t.Fatal("retained", r)
	}
	scope.RecordRetainedRevocationFailure(errors.New("lost reply"))
	if !scope.RetainedRevocationUnknown() {
		t.Fatal("unknown revocation not reported")
	}
	scope.ForgetRetained()
	if _, ok := scope.Retained(); ok || scope.RetainedRevocationUnknown() {
		t.Fatal("participant kept after forget")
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
