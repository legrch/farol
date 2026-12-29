package resume_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	custodyapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	folderapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	resumeapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func TestTheSlotHoldClaimsTheConnectorsOperation(t *testing.T) {
	owner := &admission.Slot{}
	hold := capability.StartSlot(owner)
	if hold.Busy() {
		t.Fatal("held")
	}
	release, ok := hold.Claim()
	if !ok || !hold.Busy() || !owner.Busy() {
		t.Fatal("not claimed")
	}
	if _, again := hold.Claim(); again {
		t.Fatal("it was given twice")
	}
	release()
	if hold.Busy() {
		t.Fatal("it stayed held")
	}
}

// The connection check's store and native edge, as far as its claim goes.
type attempts struct {
	checksvc.Store
	claimed  bool
	claiming func()
}

func (a *attempts) ClaimConnectionCheck(_ context.Context, request connector.Request) (connector.Entry, bool, error) {
	a.claimed = true
	if a.claiming != nil {
		a.claiming()
	}
	return connector.Entry{Request: request, Phase: connector.Claimed}, true, nil
}
func (a attempts) AdvanceConnectionCheck(_ context.Context, _ string, phase connector.Phase, _ *connector.Receipt) (connector.Entry, bool, error) {
	return connector.Entry{Phase: phase}, false, nil
}

func (a *attempts) CheckStatus(context.Context, string) (connector.Entry, bool, error) {
	if a.claimed {
		panic("synthetic preparation failure")
	}
	return connector.Entry{}, false, nil
}

// The slot tests reach the native binding on claim, before any dispatch.
type runningCheck struct {
	capability.ConnectionCheckNative
	shown *document.Object
}

func (r runningCheck) Current(context.Context) *document.Object { return r.shown }
func (runningCheck) Serving(context.Context) bool               { return true }
func (runningCheck) Unconfirmed(context.Context) bool           { return false }
func (runningCheck) Claimed(string) (bool, error)               { return false, nil }
func (runningCheck) Fence() *connector.FenceRecovery {
	return &connector.FenceRecovery{Status: "reconciled"}
}
func (runningCheck) Attach(context.Context, connector.AppScope, func() bool) connector.AttachmentRecord {
	panic("unexpected attachment before dispatch")
}
func (runningCheck) CurrentConnectionCheck(context.Context) (client.ConnectionCheckBinding, error) {
	return client.ConnectionCheckBinding{BuildID: "build", RuntimeID: "live", ConnectorGeneration: "1", ComputerGeneration: "1", ChallengeDigest: strings.Repeat("a", 64)}, nil
}

func connectionCheck(t *testing.T, slot capability.CheckSlot, store attempts) *checksvc.Owner {
	t.Helper()
	ready := runningCheck{shown: object(t, []byte(`{"revision":7,
 "computer":{"generation":1,"workspaces":[{"workspaceId":"work"}]},
 "connectors":{"secureMcp":{"generation":1,"profile":"farol","tunnelId":"tunnel","tunnelClient":{"protocol":"p"},"credential":"stored",
 "chatgptApp":{"name":"app","tunnelId":"tunnel","connectorGeneration":1},
 "runtime":{"state":"ready","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","connectorGeneration":1,"observedAt":"t"},
 "challenge":{"value":"v","challengeSha256":"`+strings.Repeat("a", 64)+`","runtimeGeneration":"live","computerGeneration":1,"buildId":"build","preparedAt":"t"},
 "attachment":null,"lastVerifiedAttachment":null}},
 "setup":{"computer":{"verified":{"configRevision":1,"workspaceId":"work"}},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`))}
	owner, err := checksvc.New(checksvc.Dependencies{Store: &store, Native: ready, Digester: connectorinfra.Digest{},
		Scope: checksvc.Scope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"},
		Slot:  slot, Timers: systemclock.System{}, Readiness: checksvc.Readiness{Records: ready, Process: ready, Claims: ready, Recovered: ready, Attachments: ready, BuildID: "build"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := owner.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return owner
}

// read is the settings document as custody reads it first in each command.
type read struct {
	capability.ConnectorRecords
	during func()
}

func (r *read) Current(context.Context) *document.Object {
	if during := r.during; during != nil {
		r.during = nil
		during()
	}
	return nil
}

// checked is one check or verification over the real slot. run takes it through
// its whole claim with during inside, and answers the code it was refused with.
type checked struct {
	name, refused string
	run           func(during func()) string
}

// checks are the real owners of the checks and verifications over one slot.
func checks(t *testing.T, slot *admission.Slot) []checked {
	t.Helper()
	ctx := context.Background()
	custody := func(during func()) (*custodyapp.Service, *read) {
		records := &read{during: during}
		return custodyapp.New(custodyapp.Dependencies{Records: records, Slot: slot}), records
	}
	return []checked{
		{"the connection check", "COMPUTER_CONNECTION_CHECK_BUSY", func(during func()) string {
			owner := connectionCheck(t, slot, attempts{})
			if _, _, err := owner.Claim(ctx, "check", "print"); err != nil {
				return err.Error()
			}
			during()
			if _, err := owner.RefuseBeforeDispatch(ctx, "check"); err != nil {
				t.Fatal(err)
			}
			return ""
		}},
		{"the app check's claim", "CHATGPT_TASK_IN_PROGRESS", func(during func()) string {
			service, _ := custody(during)
			result, err := service.Claim(ctx, custodyapp.ClaimCommand{})
			if err != nil {
				t.Fatal(err)
			}
			return result.Code
		}},
		{"the app check's record", "CONNECTOR_ALREADY_RUNNING", func(during func()) string {
			service, _ := custody(during)
			result, err := service.Attach(ctx, custodyapp.AttachCommand{})
			if err != nil {
				t.Fatal(err)
			}
			return result.Code
		}},
		{"the folder verification", "CONNECTOR_STOP_REQUIRED", func(during func()) string {
			_, a, _ := checking(t)
			a.slot = slot
			folders, _ := foldersOver(a)
			a.reading = during
			// The owner's click carries no connector fact of its own.
			result, err := folders.Folders.Verify(ctx, folderapp.VerifyCommand{WorkspaceID: workspace})
			if err != nil {
				t.Fatal(err)
			}
			if result.Code == "CONNECTOR_STOP_REQUIRED" && len(a.asked) != 0 {
				t.Fatal("a refused verification read the folder", a.asked)
			}
			return result.Code
		}},
	}
}

// A check under way refuses a start and a resume's drain at once, and frees the
// slot for them when it ends.
func TestAStartAndADrainAreRefusedWhileACheckIsUnderWay(t *testing.T) {
	c, around, _ := starts(t)
	for _, one := range checks(t, around.slot) {
		ran := false
		one.run(func() {
			ran = true
			answer := c.Start(context.Background(), false, false)
			if answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_ALREADY_RUNNING" || around.running {
				t.Fatal(one.name, answer.Status, answer.Code)
			}
			if _, ok := around.slot.Claim(); ok {
				t.Fatal(one.name, "the drain took the slot")
			}
		})
		if !ran || around.slot.Busy() {
			t.Fatal(one.name, ran, around.slot.Busy())
		}
	}
	if answer := c.Start(context.Background(), false, false); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
}

// A start under way answers every check at once, and runs to its own end.
func TestEveryCheckIsRefusedWhileAStartIsUnderWay(t *testing.T) {
	c, around, _ := starts(t)
	all := checks(t, around.slot)
	codes := map[string]string{}
	around.sending = func() {
		for _, one := range all {
			codes[one.name] = one.run(func() {
				// A refused custody command still reads the document it answers
				// with; nothing else of a check may run.
				if !strings.HasPrefix(one.name, "the app check") {
					t.Fatal(one.name, "ran beside the start")
				}
			})
		}
	}
	if answer := c.Start(context.Background(), false, false); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	for _, one := range all {
		if codes[one.name] != one.refused {
			t.Fatal(one.name, codes[one.name])
		}
	}
	if around.slot.Busy() {
		t.Fatal("still held")
	}
}

// Right after a Stop ended the checks the settings still name the connector it
// stops: a check that began then would spend its challenge for nothing.
func TestNoCheckBeginsUntilAStopHasEnded(t *testing.T) {
	slot := &admission.Slot{}
	stopped := slot.Stop()
	slot.EndChecks()
	for _, one := range checks(t, slot)[:2] {
		if got := one.run(func() {}); got != one.refused {
			t.Fatal(one.name, got)
		}
	}
	stopped()
	for _, one := range checks(t, slot)[:2] {
		if got := one.run(func() {}); got == one.refused {
			t.Fatal(one.name, got)
		}
	}
}

func TestACheckThatPanicsOrLosesItsCallerFreesTheSlot(t *testing.T) {
	c, around, _ := starts(t)
	panics := func(name string, run func()) {
		defer func() {
			if recover() == nil {
				t.Fatal(name, "no panic")
			}
			if around.slot.Busy() {
				t.Fatal(name, "still held")
			}
		}()
		run()
	}
	// The other checks run what follows inside the one call which claimed.
	for _, one := range checks(t, around.slot)[1:] {
		panics(one.name, func() { one.run(func() { panic("synthetic") }) })
	}
	// A connection check holds between its steps: a claim which panics takes no
	// hold, and a step which panics ends the one it has (the store panics
	// on the preparation read).
	panics("a claim", func() {
		_, _, _ = connectionCheck(t, around.slot, attempts{claiming: func() { panic("synthetic") }}).
			Claim(context.Background(), "check", "print")
	})
	prepared := connectionCheck(t, around.slot, attempts{})
	if _, _, err := prepared.Claim(context.Background(), "check", "print"); err != nil || !around.slot.Busy() {
		t.Fatal(err)
	}
	panics("a preparation", func() {
		_, _, _ = prepared.Prepare(context.Background(), "check", client.ConnectionCheckSelection{})
	})
	// The caller of a connection check leaves during its claim and between its
	// steps.
	ctx, cancel := context.WithCancel(context.Background())
	owner := connectionCheck(t, around.slot, attempts{claiming: cancel})
	if _, _, err := owner.Claim(ctx, "check", "print"); err != nil || around.slot.Busy() {
		t.Fatal(err, around.slot.Busy())
	}
	owner = connectionCheck(t, around.slot, attempts{})
	if _, _, err := owner.Claim(context.Background(), "check", "print"); err != nil || !around.slot.Busy() {
		t.Fatal(err)
	}
	if _, _, err := owner.Prepare(ctx, "check", client.ConnectionCheckSelection{}); !errors.Is(err, connector.ErrRefused) || around.slot.Busy() {
		t.Fatal(err, around.slot.Busy())
	}
	if answer := c.Start(context.Background(), false, false); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
}

// The resume takes both holds to record a saved connection as owed, gives them
// back and checks the folder, which claims the slot itself, then starts.
func TestTheResumesFolderCheckIsNotRefusedByTheResumesOwnHolds(t *testing.T) {
	ctx := context.Background()
	_, a, _ := checking(t)
	records := saved(t, "document ready", strings.NewReplacer(
		`"00000000-0000-4000-8000-000000000001"`, `"`+workspace+`"`,
		`/tmp/farol-onboarding-fixture`, a.root,
		`"device": "1"`, `"device": "`+a.measured.Device+`"`, `"inode": "2"`, `"inode": "`+a.measured.Inode+`"`))
	a.owner = records.Settings
	folderRecords := settingssvc.Folders{Settings: a.owner}
	if marked := folderRecords.MarkUnknown(ctx, workspace); marked.Status != connector.RecordDone {
		t.Fatal(marked.Status, marked.Code)
	}
	// One owner of the holds stands behind the drain, the check and the start.
	folders, holder := foldersOver(a)
	c, outer := startsOver(records, holder, a.slot)
	held, owed := 0, ""
	a.reading = func() {
		// The drain, which took both holds, recorded the connection as owed.
		owed = records.Current(ctx).Text("connectors.secureMcp.runtime.state")
		// The check's own claim: a start is refused while it reads.
		if _, ok := a.slot.Claim(); !ok {
			held++
		}
	}
	check := &counted{ResumeFolders: folders}
	resume := resumeapp.New(resumeapp.Dependencies{Records: settingssvc.Resumes{Settings: a.owner, Now: time.Now},
		Checks: folderRecords, Connector: c, Folders: check, Desktop: a,
		Authority: outer.reservation, Slot: outer.slot,
		Timers: systemclock.System{}, BuildID: strings.Repeat("a", 64)})
	t.Cleanup(func() { _, _ = resume.Close(ctx, resumeapp.CloseCommand{}) })
	launched, err := resume.Launch(ctx, resumeapp.LaunchCommand{Environment: "preview", BuildEnvironment: "preview",
		PreviousRunClean: true, Settled: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(check.answers) == 0 || check.answers[0].Status != connector.RecordDone || check.answers[0].Code != "" || held == 0 || owed != "unreachable" {
		t.Fatal(check.answers, held, owed)
	}
	if launched.Outcome != resumeapp.Started || !outer.running {
		t.Fatal(launched.Outcome, outer.running)
	}
	if outer.slot.Busy() || outer.reservation.Held(ctx) {
		t.Fatal("still held")
	}
}
