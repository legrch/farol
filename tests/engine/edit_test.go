//go:build darwin || linux

package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

const (
	before    = "status = draft\n"
	after     = "status = published\n"
	operation = "edit-status-1"
)

func digest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// writing is a run with one writable approved folder and a connector session.
func writing(t *testing.T) (*fixture, *engine, *connector, string) {
	t.Helper()
	fx := newFixture(t)
	file := fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	c := e.connect(e.approve(fx.workspace, "write"), "runtime-writing")
	c.discover()
	return fx, e, c, file
}

// again is the next start over a killed engine: a fresh session, the settings
// published again and a new connector session.
func again(t *testing.T, fx *fixture) (*engine, *connector) {
	t.Helper()
	e := fx.start(t)
	state, _ := e.publish("publish-again")
	if state.Served != "granted" || state.Publication == nil {
		t.Fatalf("the approval did not survive: %s", state.Served)
	}
	c := e.connect(*state.Publication, "runtime-"+e.lifetime)
	c.discover()
	return e, c
}

// completed reads the answer of a mutation that was applied.
func completed(t *testing.T, outcome wire.Outcome, file string) wire.ComputerConnectorMutationResponse {
	t.Helper()
	response := data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse", outcome)
	receipt := response.Receipt
	if response.Phase != "completed" || response.OperationId != operation || receipt == nil || receipt.Operation != "edit" || receipt.RelativePath != file ||
		receipt.Replacements != 1 || value(receipt.BeforeSHA256) != digest(before) || receipt.AfterSHA256 != digest(after) {
		t.Fatalf("receipt: %s", outcome.Data)
	}
	return response
}

// unrepeated requires that the same operation, sent again over the content it
// would apply to, changes nothing and never answers that it ran. The original
// content is put back first, so that only the operation's own identity can stop
// a second application: the same edit under a new operation is then applied.
func unrepeated(t *testing.T, c *connector, file string) {
	t.Helper()
	must(t, os.WriteFile(file, []byte(before), 0600))
	outcome := c.call("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation)
	content(t, file, before)
	if outcome.Status != "refused" && outcome.Status != "unknown" {
		t.Fatalf("the repeated operation answered %s %s: %s", outcome.Status, value(outcome.Code), outcome.Data)
	}
	t.Logf("the repeated operation answers %s %s", outcome.Status, value(outcome.Code))
	control := "control-" + c.opened.Endpoint.Binding.RuntimeId
	applied := data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse",
		c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), control))
	if applied.Phase != "completed" || applied.OperationId != control {
		t.Fatalf("the same edit under a new operation was not applied: %+v", applied)
	}
	content(t, file, after)
}

func TestAnEditIsAppliedOnceAndItsReceiptOutlivesAKill(t *testing.T) {
	t.Parallel()
	fx, e, c, file := writing(t)
	done := completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
	content(t, file, after)
	e.kill(t)
	// The member never left: its marker stays, and the next run starts over it.
	died := fx.markers(t)
	if len(died) != 1 {
		t.Fatalf("the killed member's marker: %v", died)
	}

	second, next := again(t, fx)
	if now := fx.markers(t); len(now) != 2 || !slices.Contains(now, died[0]) {
		t.Fatalf("members after the next start: %v, the killed one was %v", now, died)
	}
	kept := completed(t, next.receipt(operation, "status.txt"), "status.txt")
	// The receipt still names the run that made the change.
	if kept.Origin != done.Origin {
		t.Fatalf("the receipt changed its origin: %+v, was %+v", kept.Origin, done.Origin)
	}
	unrepeated(t, next, file)
	// The refused repeat hides nothing of the stored receipt from this session.
	completed(t, next.receipt(operation, "status.txt"), "status.txt")
	second.kill(t)
	_, last := again(t, fx)
	completed(t, last.receipt(operation, "status.txt"), "status.txt")
	fx.absent(t, "status = draft", "status = published")
}

// After a clean restart the same operation sent again runs nothing, hides
// nothing of the first run's receipt and leaves the run able to retire.
func TestARepeatAfterARestartHidesAndHoldsNothing(t *testing.T) {
	t.Parallel()
	fx, e, c, file := writing(t)
	done := completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
	e.stop(t)

	second, next := again(t, fx)
	unrepeated(t, next, file)
	if kept := completed(t, next.receipt(operation, "status.txt"), "status.txt"); kept.Origin != done.Origin {
		t.Fatalf("the receipt changed its origin: %+v, was %+v", kept.Origin, done.Origin)
	}
	second.stop(t)

	// Without the read the run retires too: the repeat left nothing to settle.
	third, unread := again(t, fx)
	unrepeated(t, unread, file)
	third.stop(t)
}

// The engine dies as soon as the file changes and before its answer is read.
// The next run starts, even over a record that was still being written, and
// holds the receipt or says it does not know; it never applies the operation a
// second time.
func TestAKillAtTheMomentOfAnEditNeverRepeatsIt(t *testing.T) {
	t.Parallel()
	fx, e, c, file := writing(t)
	c.start("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation)
	deadline := time.Now().Add(answerBound)
	for {
		held, err := os.ReadFile(file)
		if err == nil && string(held) == after {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the edit did not appear")
		}
		time.Sleep(200 * time.Microsecond)
	}
	e.kill(t)
	content(t, file, after)
	left := staged(t, fx, "mutations")
	_, next := again(t, fx)
	outcome := next.receipt(operation, "status.txt")
	switch {
	case outcome.Status == "ok":
		response := data[wire.ComputerConnectorMutationResponse](t, "ComputerConnectorMutationResponse", outcome)
		if response.Phase == "completed" {
			completed(t, outcome, "status.txt")
		} else if response.Phase != "outcome_unknown" {
			t.Fatalf("an applied edit reads as %s: %s", response.Phase, outcome.Data)
		}
		t.Logf("after the kill the operation reads %s", response.Phase)
	case outcome.Status == "unknown":
		t.Logf("after the kill the operation reads unknown %s", value(outcome.Code))
	default:
		t.Fatalf("an applied edit reads as %s %s", outcome.Status, value(outcome.Code))
	}
	// What the kill left is out of the journal and kept.
	if len(staged(t, fx, "mutations")) != 0 || !slices.Equal(staged(t, fx, "mutations-leftovers"), left) {
		t.Fatalf("left %v, kept %v", left, staged(t, fx, "mutations-leftovers"))
	}
	t.Logf("the kill left %v", left)
	content(t, file, after)
	unrepeated(t, next, file)
}

// staged lists the journal writer's leftover temporaries in one directory of
// the profile's Computer root.
func staged(t *testing.T, fx *fixture, directory string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(fx.profile, "computer", directory))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	must(t, err)
	var found []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			found = append(found, entry.Name())
		}
	}
	return found
}

// A kill inside the journal's own write leaves its temporary behind. The next
// start sets it aside, reads the published record and repeats nothing. The
// temporary is planted, because the moment cannot be hit on demand.
func TestALeftoverJournalTemporaryIsSetAsideByTheNextStart(t *testing.T) {
	t.Parallel()
	fx, e, c, file := writing(t)
	completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
	e.kill(t)
	journal := filepath.Join(fx.profile, "computer", "mutations")
	records, err := os.ReadDir(journal)
	must(t, err)
	if len(records) != 1 {
		t.Fatalf("records: %v", records)
	}
	leftover := "." + records[0].Name() + ".tmp-0011223344556677"
	must(t, os.WriteFile(filepath.Join(journal, leftover), []byte("{"), 0600))

	second, next := again(t, fx)
	if left := staged(t, fx, "mutations"); len(left) != 0 {
		t.Fatalf("left in the journal: %v", left)
	}
	content(t, filepath.Join(fx.profile, "computer", "mutations-leftovers", leftover), "{")
	completed(t, next.receipt(operation, "status.txt"), "status.txt")
	unrepeated(t, next, file)
	// And the start after that one has nothing left to do.
	second.kill(t)
	_, last := again(t, fx)
	completed(t, last.receipt(operation, "status.txt"), "status.txt")
	content(t, filepath.Join(fx.profile, "computer", "mutations-leftovers", leftover), "{")
}
