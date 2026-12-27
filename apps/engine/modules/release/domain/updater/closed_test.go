package updater

import (
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

// These are measured facts supplied to pure rules, not real locks or exits.
var (
	owned  = ClosedOwnership{ProfileHeld: true, PromotionHeld: true, SlotHeld: true, PreviousWriterGone: true, PreviousHelperGone: true}
	proven = Closure{Receipt: release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-10-12T12:00:00Z", LastQuitSHA256: strings.Repeat("a", 64), StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}}, Desktop: release.HelperSelfIdentity{PID: 45, ProcessStart: "original"}, MarkerAbsent: true, Drained: true, ProcessGone: true}
	asked  = QuitRequest{PromotionHeld: true, Checked: true, Desktop: proven.Desktop, StartedAt: proven.Receipt.StartedAt, PreviousReceipt: "previous"}
)

// claimed is a command that found the application closed already.
func claimed(t *testing.T) *ClosedCommand {
	t.Helper()
	c := RequestClosedUpdate()
	if !c.BeginPreflight() || !c.ClaimIfVacant() || !c.BeginInspection() {
		t.Fatal("claim failed")
	}
	return c
}

func TestClosedCommandGoesOneWayAndIsSpentOnce(t *testing.T) {
	steps := []struct {
		name string
		take func(*ClosedCommand) bool
	}{
		{"preflight", (*ClosedCommand).BeginPreflight},
		{"quit", func(c *ClosedCommand) bool { return c.RequestQuit(asked) }},
		{"closed", func(c *ClosedCommand) bool { return c.ConfirmQuit(proven) }},
		{"claim", (*ClosedCommand).ClaimIfVacant},
		{"inspection", (*ClosedCommand).BeginInspection},
		{"settle", func(c *ClosedCommand) bool { return c.MaySettleLocally(owned, proven) }},
		{"admission", func(c *ClosedCommand) bool { return c.AdmitClosure(proven) }},
	}
	for done := 0; done <= len(steps); done++ {
		for next, step := range steps {
			c := RequestClosedUpdate()
			copy := *c
			for _, taken := range steps[:done] {
				if !taken.take(c) {
					t.Fatal("refused in order", taken.name)
				}
			}
			// The claim is the only step that may follow two others.
			if want := next == done || step.name == "claim" && done == 1; step.take(&copy) != want {
				t.Errorf("%s after %d steps, want %v", step.name, done, want)
			}
		}
	}
	for done := 1; done <= len(steps); done++ {
		c := RequestClosedUpdate()
		for _, taken := range steps[:done] {
			taken.take(c)
		}
		c.AbandonLocal()
		for _, step := range steps {
			if step.take(c) {
				t.Fatal("an abandoned command went on", done, step.name)
			}
		}
		if _, ok := c.BeginHandoff(); ok {
			t.Fatal("an abandoned command reached a helper", done)
		}
	}
	for _, none := range []*ClosedCommand{nil, {}} {
		none.AbandonLocal()
		if none.BeginPreflight() || none.RequestQuit(asked) || none.ClaimIfVacant() || none.Unsettled() {
			t.Fatal("ordinary Quit started an update")
		}
	}
}

// Neither a confirmed Quit nor a helper that refused clears it.
func TestUnaccountedExclusionStaysUnknown(t *testing.T) {
	c := RequestClosedUpdate()
	copy := *c
	if !c.BeginPreflight() || c.Unsettled() {
		t.Fatal("unknown before anything")
	}
	copy.Unaccount()
	if !c.RequestQuit(asked) || !c.ConfirmQuit(proven) || !c.Unsettled() {
		t.Fatal("a confirmed Quit cleared the exclusion")
	}
	c.AbandonLocal()
	if !c.Unsettled() {
		t.Fatal("the end of the command cleared the exclusion")
	}
	for _, none := range []*ClosedCommand{nil, {}} {
		none.Unaccount()
	}
}

func TestQuitNeedsThePreflightAndTheLease(t *testing.T) {
	for name, change := range map[string]func(*QuitRequest){
		"no lease":     func(r *QuitRequest) { r.PromotionHeld = false },
		"no preflight": func(r *QuitRequest) { r.Checked = false },
		"no process":   func(r *QuitRequest) { r.Desktop.PID = 1 },
		"no start":     func(r *QuitRequest) { r.Desktop.ProcessStart = "" },
		"no marker":    func(r *QuitRequest) { r.StartedAt = "" },
	} {
		c := RequestClosedUpdate()
		r := asked
		change(&r)
		if !c.BeginPreflight() || c.RequestQuit(r) || c.Unsettled() || c.RequestQuit(asked) || c.ClaimIfVacant() {
			t.Error(name)
		}
	}
}

func TestQuitIsConfirmedOnlyByTheDesktopThatWasAsked(t *testing.T) {
	for name, change := range map[string]func(*Closure){
		"another process": func(c *Closure) { c.Desktop.PID++ },
		"reused PID":      func(c *Closure) { c.Desktop.ProcessStart = "reused" },
		"another run":     func(c *Closure) { c.Receipt.StartedAt = "2026-10-12T13:00:00Z" },
		"earlier receipt": func(c *Closure) { c.Receipt.LastQuitSHA256 = asked.PreviousReceipt },
		"not drained":     func(c *Closure) { c.Drained = false },
		"marker left":     func(c *Closure) { c.MarkerAbsent = false },
		"still alive":     func(c *Closure) { c.ProcessGone = false },
		"no evidence":     func(c *Closure) { *c = Closure{} },
	} {
		c := RequestClosedUpdate()
		closure := proven
		change(&closure)
		if !c.BeginPreflight() || !c.RequestQuit(asked) || !c.Unsettled() || c.ConfirmQuit(closure) || !c.Unsettled() || c.ConfirmQuit(proven) || c.ClaimIfVacant() {
			t.Error(name)
		}
	}
	// The claimed profile must have been closed by that desktop.
	for name, change := range map[string]func(*Closure){
		"another process": func(c *Closure) { c.Desktop.PID++ },
		"new receipt":     func(c *Closure) { c.Receipt.LastQuitSHA256 = strings.Repeat("b", 64) },
	} {
		c := RequestClosedUpdate()
		later := proven
		change(&later)
		if !c.BeginPreflight() || !c.RequestQuit(asked) || !c.ConfirmQuit(proven) || c.Unsettled() || !c.ClaimIfVacant() || !c.BeginInspection() ||
			c.MaySettleLocally(owned, later) || c.Unsettled() || c.MaySettleLocally(owned, proven) {
			t.Error(name)
		}
	}
	c := RequestClosedUpdate()
	zone := proven
	zone.Desktop.ProcessStart = "the same start in another zone"
	if !c.BeginPreflight() || !c.RequestQuit(asked) || !c.ConfirmQuit(proven) || !c.ClaimIfVacant() || !c.BeginInspection() || !c.MaySettleLocally(owned, zone) || !c.AdmitClosure(zone) {
		t.Fatal("the marker's own text of the start was refused")
	}
}

func TestClosedUpdateNeedsEveryOwnerBeforeItWrites(t *testing.T) {
	for name, change := range map[string]func(*ClosedOwnership){
		"another profile owns the slot":   func(o *ClosedOwnership) { o.SlotHeld = false },
		"profile promotion busy":          func(o *ClosedOwnership) { o.PromotionHeld = false },
		"busy profile":                    func(o *ClosedOwnership) { o.ProfileHeld = false },
		"writer still draining":           func(o *ClosedOwnership) { o.PreviousWriterGone = false },
		"engine died but helper survived": func(o *ClosedOwnership) { o.PreviousHelperGone = false },
	} {
		c := claimed(t)
		o := owned
		change(&o)
		if c.MaySettleLocally(o, proven) || c.Unsettled() || c.MaySettleLocally(owned, proven) || c.RequestQuit(asked) {
			t.Fatal(name)
		}
	}
	for name, identity := range map[string]release.HelperSelfIdentity{"missing": {}, "invalid pid": {PID: 1, ProcessStart: "original"}, "missing start": {PID: 45}} {
		c := claimed(t)
		bad := proven
		bad.Desktop = identity
		if c.MaySettleLocally(owned, bad) || c.MaySettleLocally(owned, proven) {
			t.Fatal(name)
		}
	}
}

func TestClosedUpdateRequiresTheSameClosedLifetime(t *testing.T) {
	proof := proven
	command := func() *ClosedCommand {
		c := claimed(t)
		if !c.MaySettleLocally(owned, proof) || !c.Unsettled() {
			t.Fatal("ownership")
		}
		return c
	}
	var absent release.HelperSelfIdentity
	pid, zero := 123, 0
	op := release.Operation{ID: strings.Repeat("a", 32), Source: release.Build{Version: "1", BuildID: strings.Repeat("a", 64), Digest: strings.Repeat("b", 64)}, Target: release.Build{Version: "2", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64)}}
	helper := release.HelperSelfIdentity{PID: int64(pid), ProcessStart: "helper"}
	l := Launch{OperationID: op.ID, Status: "terminal", PID: &pid, Closed: true, Correlated: true, Phase: ClosedPredecessorReady, Released: true, Continued: true, Exit: &LaunchExit{Code: &zero, Terminal: &Outcome{OperationID: op.ID, Kind: Succeeded, Phase: "verified"}}}
	result := ClosedResult{Operation: op, Original: helper, Exited: helper, Launch: l, Installed: op.Target, Before: proof, After: proof}
	begin := func(c *ClosedCommand) bool {
		if !c.AdmitClosure(proof) {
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
	code, another := 70, 124
	refusal := Launch{OperationID: op.ID, Status: "refused", Reason: "input", PID: &pid, Closed: true, Correlated: true, Phase: RefusedPhase, Exit: &LaunchExit{Code: &code, Terminal: &Outcome{OperationID: op.ID, Kind: Refused, Phase: RefusedPhase, Code: "input"}}}
	for name, change := range map[string]func(*Launch){
		"proven": func(*Launch) {}, "another operation": func(l *Launch) { l.OperationID = strings.Repeat("b", 32) },
		"another process": func(l *Launch) { l.PID = &another }, "continued": func(l *Launch) { l.Continued = true }, "no exit": func(l *Launch) { l.Exit = nil },
	} {
		c, l := command(), refusal
		change(&l)
		if !begin(c) || !c.AllowSend(op, helper, proof) || c.EndHandoff(false) || c.HelperRefused(l) != (name == "proven") || c.Unsettled() != (name != "proven") || c.HelperRefused(refusal) {
			t.Error("refusal of the helper", name)
		}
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
		if changed.After != proof && command().AdmitClosure(changed.After) {
			t.Error("unstable closure", name)
		}
	}
}

func TestAdmissionReturnsOnlyTheOriginalClosureBeforeHandoff(t *testing.T) {
	c := claimed(t)
	if _, ok := c.Admission(); ok || !c.MaySettleLocally(owned, proven) {
		t.Fatal("route")
	}
	if _, ok := c.Admission(); ok || !c.AdmitClosure(proven) {
		t.Fatal("admission")
	}
	alias := *c
	got, ok := alias.Admission()
	if !ok || got != proven {
		t.Fatal(got)
	}
	got.Receipt.LastQuitSHA256 = "other"
	if actual, ok := c.BeginHandoff(); !ok || actual != proven {
		t.Fatal(actual)
	}
	if _, ok := alias.Admission(); ok {
		t.Fatal("exposed after launch")
	}
}
