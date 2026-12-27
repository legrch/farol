package updater

import (
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// These are measured facts supplied to pure rules, not real locks or exits.
func TestClosedUpdateCannotFallBackOrReuseAClaim(t *testing.T) {
	held := ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, Engine: EngineAbsent, PreviousWriterGone: true, PreviousHelperGone: true}
	var ordinary ClosedCommand
	if ordinary.Route(EngineAbsent) != NoRoute || ordinary.MaySettleLocally(held) {
		t.Fatal("ordinary Quit started an update")
	}
	for engine, want := range map[EnginePresence]ClosedRoute{EngineUnknown: NoRoute, EngineRunning: SendToEngine, EngineAbsent: ClaimProfile} {
		c := RequestClosedUpdate()
		if c.Route(engine) != want || c.Route(EngineAbsent) != NoRoute || c.BeginInspection() != (want == ClaimProfile) || c.BeginInspection() || c.MaySettleLocally(held) != (want == ClaimProfile) || c.MaySettleLocally(held) {
			t.Fatal(engine)
		}
	}
	for name, change := range map[string]func(*ClosedOwnership){
		"another profile owns the slot":   func(o *ClosedOwnership) { o.SlotHeld = false },
		"profile promotion busy":          func(o *ClosedOwnership) { o.PromotionHeld = false },
		"busy profile":                    func(o *ClosedOwnership) { o.ProfileHeld = false },
		"engine appeared":                 func(o *ClosedOwnership) { o.Engine = EngineRunning },
		"unanswered probe":                func(o *ClosedOwnership) { o.Engine = EngineUnknown },
		"writer still draining":           func(o *ClosedOwnership) { o.PreviousWriterGone = false },
		"engine died but helper survived": func(o *ClosedOwnership) { o.PreviousHelperGone = false },
	} {
		c := RequestClosedUpdate()
		o := held
		change(&o)
		if c.Route(EngineAbsent) != ClaimProfile || !c.BeginInspection() || c.MaySettleLocally(o) || c.MaySettleLocally(held) || c.RequestQuit(release.HelperSelfIdentity{PID: 45, ProcessStart: "start"}, "") {
			t.Fatal(name)
		}
	}
}

func TestVacantClaimIsAnInitialObservationOnly(t *testing.T) {
	for _, previous := range []EnginePresence{EngineRunning, EngineUnknown, EngineAbsent} {
		c := RequestClosedUpdate()
		copy := *c
		c.Route(previous)
		if copy.ClaimIfVacant() != NoRoute {
			t.Fatal("attempted a fallback", previous)
		}
	}
	for _, present := range []EnginePresence{EngineRunning, EngineUnknown, EngineAbsent} {
		c := RequestClosedUpdate()
		copy := *c
		if c.ClaimIfVacant() != ClaimProfile || copy.ClaimIfVacant() != NoRoute || copy.Route(EngineRunning) != NoRoute || !c.BeginInspection() {
			t.Fatal("first claim was not exclusive")
		}
		facts := ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, Engine: present, PreviousWriterGone: true, PreviousHelperGone: true}
		if c.MaySettleLocally(facts) != (present == EngineAbsent) || copy.MaySettleLocally(facts) {
			t.Fatal("did not require one confirmation from the owner", present)
		}
	}
}

func TestLocalInspectionCannotBeReused(t *testing.T) {
	held := ClosedOwnership{true, true, true, EngineAbsent, true, true}
	for _, stage := range []string{"before inspect", "inspecting", "observing", "admitted"} {
		t.Run(stage, func(t *testing.T) {
			c := RequestClosedUpdate()
			if c.Route(EngineAbsent) != ClaimProfile {
				t.Fatal("route")
			}
			if stage == "before inspect" {
				if c.MaySettleLocally(held) {
					t.Fatal("skipped inspection")
				}
				return
			}
			if !c.BeginInspection() {
				t.Fatal("inspection")
			}
			copy := *c
			if stage != "inspecting" && !c.MaySettleLocally(held) {
				t.Fatal("ownership")
			}
			if stage == "admitted" {
				proof := Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "at", LastQuitSHA256: "digest", StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "original"}, MarkerAbsent: true, Drained: true, ProcessGone: true}
				if !c.AdmitClosure(release.HelperSelfIdentity{}, proof, proof) {
					t.Fatal("closure")
				}
			}
			c.AbandonLocal()
			if _, ok := copy.BeginHandoff(); ok || copy.BeginInspection() || copy.MaySettleLocally(held) || copy.Route(EngineAbsent) != NoRoute {
				t.Fatal("reused failed local inspection")
			}
		})
	}
}

func TestClosedUpdateRequiresTheSameClosedLifetime(t *testing.T) {
	command := func() *ClosedCommand {
		c := RequestClosedUpdate()
		if c.Route(EngineAbsent) != ClaimProfile || !c.BeginInspection() || !c.MaySettleLocally(ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, Engine: EngineAbsent, PreviousWriterGone: true, PreviousHelperGone: true}) {
			t.Fatal("claim failed")
		}
		return c
	}
	proof := Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-10-12T12:00:00Z", LastQuitSHA256: strings.Repeat("a", 64), StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "original"}, MarkerAbsent: true, Drained: true, ProcessGone: true}
	var absent release.HelperSelfIdentity
	live := proof.Desktop
	other := live
	other.ProcessStart = "reused"
	c := command()
	if !c.AdmitClosure(absent, proof, proof) || c.RequestQuit(live, "") {
		t.Fatal("already closed")
	}
	for _, owner := range []release.HelperSelfIdentity{live, other} {
		c := command()
		if !c.RequestQuit(live, "previous") || c.RequestQuit(live, "previous") || c.AdmitClosure(owner, Closure{}, proof) != (owner == live) || c.AdmitClosure(live, Closure{}, proof) {
			t.Fatal("wrong Quit owner")
		}
	}
	c = command()
	if !c.RequestQuit(live, proof.Receipt.LastQuitSHA256) || c.AdmitClosure(live, Closure{}, proof) {
		t.Fatal("stale receipt")
	}
	c = command()
	missingIdentity := proof
	missingIdentity.Desktop = absent
	if !c.RequestQuit(live, "previous") || c.AdmitClosure(live, Closure{}, missingIdentity) {
		t.Fatal("unrelated receipt accepted")
	}
	for name, identity := range map[string]release.HelperSelfIdentity{
		"missing": {}, "invalid pid": {PID: 1, ProcessStart: "original"}, "missing start": {PID: 45},
	} {
		for _, quit := range []bool{false, true} {
			c := command()
			bad := proof
			bad.Desktop = identity
			if quit && !c.RequestQuit(live, "previous") {
				t.Fatal("request quit")
			}
			arg := absent
			if quit {
				arg = live
			}
			if c.AdmitClosure(arg, bad, bad) || c.AdmitClosure(arg, proof, proof) {
				t.Fatalf("%s quit=%v accepted or replayed", name, quit)
			}
			if _, ok := c.BeginHandoff(); ok {
				t.Fatalf("%s quit=%v allowed handoff", name, quit)
			}
		}
	}
	pid, zero := 123, 0
	op := release.Operation{ID: strings.Repeat("a", 32), Source: release.Build{Version: "1", BuildID: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64)}, Target: release.Build{Version: "2", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64)}}
	helper := release.HelperSelfIdentity{PID: int64(pid), ProcessStart: "helper"}
	l := Launch{OperationID: op.ID, Status: "terminal", PID: &pid, Closed: true, Correlated: true, Phase: ClosedPredecessorReady, Released: true, Continued: true, Exit: &LaunchExit{Code: &zero, Terminal: &Outcome{OperationID: op.ID, Kind: Succeeded, Phase: "verified"}}}
	result := ClosedResult{Operation: op, Original: helper, Exited: helper, Launch: l, Installed: op.Target, Before: proof, After: proof}
	begin := func(c *ClosedCommand) bool {
		if !c.AdmitClosure(absent, proof, proof) {
			return false
		}
		copy := *c
		got, ok := c.BeginHandoff()
		_, replay := copy.BeginHandoff()
		return ok && got == proof && !replay
	}
	for _, started := range []bool{false, true} {
		c := command()
		if !begin(c) || (started && !c.AllowSend(op, helper, proof)) || c.EndHandoff(false) || c.AllowSend(op, helper, proof) || c.EndHandoff(true) || c.Verified(result) {
			t.Fatal("failed handoff became verified")
		}
	}
	sent := func() *ClosedCommand {
		c := command()
		if !begin(c) || !c.AllowSend(op, helper, proof) || c.AllowSend(op, helper, proof) || c.Verified(result) || !c.EndHandoff(true) {
			t.Fatal("wrong send count")
		}
		return c
	}
	completed := sent()
	if !completed.Verified(result) || completed.Verified(result) {
		t.Fatal("missing success")
	}
	for name, change := range map[string]func(*ClosedResult){
		"matching substitute receipts": func(r *ClosedResult) { r.Before.Receipt.LastQuitSHA256 = strings.Repeat("f", 64); r.After = r.Before },
		"matching substitute profiles": func(r *ClosedResult) { r.Before.Receipt.StateIdentity.Inode = "77"; r.After = r.Before },
		"matching substitute helpers":  func(r *ClosedResult) { r.Original.ProcessStart = "another"; r.Exited = r.Original },
		"no original exit":             func(r *ClosedResult) { r.Exited = absent },
		"another helper":               func(r *ClosedResult) { r.Exited.ProcessStart = "other" },
		"other operation":              func(r *ClosedResult) { r.Operation.ID = strings.Repeat("b", 32) },
		"same version different build": func(r *ClosedResult) { r.Installed.BuildID = op.Source.BuildID },
		"continued":                    func(r *ClosedResult) { r.Launch.Status = "continued"; r.Launch.Exit = nil },
		"reopened":                     func(r *ClosedResult) { r.After.MarkerAbsent = false },
		"new receipt":                  func(r *ClosedResult) { r.After.Receipt.LastQuitSHA256 = strings.Repeat("e", 64) },
		"not drained":                  func(r *ClosedResult) { r.Before.Drained = false; r.After = r.Before },
		"alive":                        func(r *ClosedResult) { r.After.ProcessGone = false },
	} {
		changed := result
		change(&changed)
		attempt := sent()
		if attempt.Verified(changed) || attempt.Verified(result) {
			t.Error(name)
		}
		if changed.Before != proof {
			c := command()
			if !begin(c) || c.AllowSend(op, helper, changed.Before) || c.AllowSend(op, helper, proof) {
				t.Error("wrong pre-send admission", name)
			}
		}
		if changed.After != proof && command().AdmitClosure(absent, proof, changed.After) {
			t.Error("unstable closure", name)
		}
	}
}

func TestAdmissionReturnsOnlyTheOriginalClosureBeforeHandoff(t *testing.T) {
	proof := Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "at", LastQuitSHA256: "digest", StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "previous"}, MarkerAbsent: true, Drained: true, ProcessGone: true}
	c := RequestClosedUpdate()
	if _, ok := c.Admission(); ok || c.Route(EngineAbsent) != ClaimProfile || !c.BeginInspection() || !c.MaySettleLocally(ClosedOwnership{true, true, true, EngineAbsent, true, true}) {
		t.Fatal("route")
	}
	if _, ok := c.Admission(); ok || !c.AdmitClosure(release.HelperSelfIdentity{}, proof, proof) {
		t.Fatal("admission")
	}
	alias := *c
	got, ok := alias.Admission()
	if !ok || got != proof {
		t.Fatal(got)
	}
	got.Receipt.LastQuitSHA256 = "other"
	if actual, ok := c.BeginHandoff(); !ok || actual != proof {
		t.Fatal(actual)
	}
	if _, ok := alias.Admission(); ok {
		t.Fatal("exposed after launch")
	}
}
