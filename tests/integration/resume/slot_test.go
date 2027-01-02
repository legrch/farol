package resume_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	resumecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/resume"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func TestTheSlotHoldClaimsTheConnectorsOperation(t *testing.T) {
	owner := slotcap.New(&sync.Mutex{})
	hold := capabilityport.StartSlot(owner)
	if hold.Busy() {
		t.Fatal("held")
	}
	release := hold.Claim()
	if release == nil || !hold.Busy() || !owner.Busy() {
		t.Fatal("not claimed")
	}
	if again := hold.Claim(); again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if hold.Busy() {
		t.Fatal("it stayed held")
	}
}

// checked is one check or verification over the real slot. run takes it through
// its whole claim with during inside, and answers the code it was refused with.
type checked struct {
	name    string
	refused string
	run     func(during func()) string
}

// checks are the real owners of the verifications over one slot.
func checks(t *testing.T, tried *slotcap.Capability) []checked {
	t.Helper()
	ctx := context.Background()
	return []checked{
		{"the folder verification", "CONNECTOR_STOP_REQUIRED", func(during func()) string {
			_, a, _ := checking(t)
			a.slot = tried
			folders, _ := foldersOver(a)
			a.reading = during
			// The owner's click carries no connector fact of its own.
			result, err := folders.Folders.Verify(ctx, capabilityport.FolderVerifyParams{
				Facts:        folder.Facts{},
				Verification: authority.Verification{WorkspaceID: workspaceID},
			})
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
	for _, one := range checks(t, around.s) {
		ran := false
		one.run(func() {
			ran = true
			answer := c.Start(context.Background(), capabilityport.ConnectionStart{})
			if answer.Status != connector.RecordRefused || answer.Code != "CONNECTOR_ALREADY_RUNNING" || around.running {
				t.Fatal(one.name, answer.Status, answer.Code)
			}
			if release := around.s.Claim(); release != nil {
				t.Fatal(one.name, "the drain took the slot")
			}
		})
		if !ran || around.s.Busy() {
			t.Fatal(one.name, ran, around.s.Busy())
		}
	}
	if answer := c.Start(context.Background(), capabilityport.ConnectionStart{}); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
}

// A start under way answers every check at once, and runs to its own end.
func TestEveryCheckIsRefusedWhileAStartIsUnderWay(t *testing.T) {
	c, around, _ := starts(t)
	all := checks(t, around.s)
	codes := map[string]string{}
	around.sending = func() {
		for _, one := range all {
			codes[one.name] = one.run(func() {
				t.Fatal(one.name, "ran beside the start")
			})
		}
	}
	if answer := c.Start(context.Background(), capabilityport.ConnectionStart{}); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	for _, one := range all {
		if codes[one.name] != one.refused {
			t.Fatal(one.name, codes[one.name])
		}
	}
	if around.s.Busy() {
		t.Fatal("still held")
	}
}

// A Stop blocks a hold across calls. Folder verification takes a single call.
func TestAStopRefusesNewHoldsButAllowsFolderVerification(t *testing.T) {
	seat := slotcap.New(&sync.Mutex{})
	stopped := seat.Stop()
	seat.EndChecks()
	if release := seat.Hold(func() {}); release != nil {
		t.Fatal("a hold began during stop")
	}
	verify := func() {
		t.Helper()
		for _, one := range checks(t, seat) {
			ran := false
			if got := one.run(func() { ran = true }); got == one.refused || !ran {
				t.Fatal(one.name, got, ran)
			}
		}
	}
	verify()
	stopped()
	release := seat.Hold(func() {})
	if release == nil {
		t.Fatal("a hold was refused after stop")
	}
	release()
	verify()
}

func TestACheckThatPanicsOrLosesItsCallerFreesTheSlot(t *testing.T) {
	c, around, _ := starts(t)
	panics := func(name string, run func()) {
		defer func() {
			if recover() == nil {
				t.Fatal(name, "no panic")
			}
			if around.s.Busy() {
				t.Fatal(name, "still held")
			}
		}()
		run()
	}
	// The checks run what follows inside the one call which claimed.
	for _, one := range checks(t, around.s) {
		panics(one.name, func() { one.run(func() { panic("synthetic") }) })
	}
	if answer := c.Start(context.Background(), capabilityport.ConnectionStart{}); answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
}

// The resume takes both holds to record a saved connection as owed, gives them
// back and checks the folder, which claims the slot itself, then starts.
func TestTheResumesFolderCheckIsNotRefusedByTheResumesOwnHolds(t *testing.T) {
	ctx := context.Background()
	_, a, _ := checking(t)
	records := saved(t, "document ready", strings.NewReplacer(
		`"00000000-0000-4000-8000-000000000001"`, `"`+workspaceID+`"`,
		`/tmp/farol-onboarding-fixture`, a.root,
		`"device": "1"`, `"device": "`+a.measured.Device+`"`, `"inode": "2"`, `"inode": "`+a.measured.Inode+`"`))
	a.owner = records
	folderRecords := a.owner
	if marked := folderRecords.Record(ctx, request.Uncertain(workspaceID)); marked.Status != connector.RecordDone {
		t.Fatal(marked.Status, marked.Code)
	}
	// One owner of the holds stands behind the drain, the check and the start.
	folders, _ := foldersOver(a)
	c, outer := startsOver(records, a.reservation, a.slot)
	held, owed := 0, ""
	a.reading = func() {
		// The drain, which took both holds, recorded the connection as owed.
		owed = records.Current(ctx).Text("connectors.secureMcp.runtime.state")
		// The check's own claim: a start is refused while it reads.
		if release := a.slot.Claim(); release == nil {
			held++
		}
	}
	check := &counted{ResumeFolders: folders}
	again := resumecap.New(resumecap.Deps{
		Connection: idleEvents{},
		Records:    a.owner,
		Now:        time.Now,
		Checks:     folderRecords,
		Connector:  c,
		Folders:    check,
		Desktop:    a,
		Authority:  outer.reservation,
		Slot:       outer.s,
		Timers:     systemclock.System{},
		BuildID:    strings.Repeat("a", 64),
	})
	t.Cleanup(func() { _ = again.Close(ctx) })
	launched, err := again.Launch(ctx, capabilityport.ConnectionLaunch{
		Environment:      "preview",
		BuildEnvironment: "preview",
		PreviousRunClean: true,
		Settled:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(check.answers) == 0 || check.answers[0].Status != connector.RecordDone || check.answers[0].Code != "" || held == 0 || owed != "unreachable" {
		t.Fatal(check.answers, held, owed)
	}
	if launched != "started" || !outer.running {
		t.Fatal(launched, outer.running)
	}
	if outer.s.Busy() || outer.reservation.Held(ctx) {
		t.Fatal("still held")
	}
}
