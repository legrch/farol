//go:build darwin || linux

package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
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
// content is put back first, so that only the operation's own identity can stop a second
// application.
func unrepeated(t *testing.T, c *connector, file string) {
	t.Helper()
	must(t, os.WriteFile(file, []byte(before), 0600))
	outcome := c.call("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation)
	content(t, file, before)
	if outcome.Status != "refused" && outcome.Status != "unknown" {
		t.Fatalf("the repeated operation answered %s %s: %s", outcome.Status, value(outcome.Code), outcome.Data)
	}
	t.Logf("the repeated operation answers %s %s", outcome.Status, value(outcome.Code))
}

func TestAnEditIsAppliedOnceAndItsReceiptOutlivesAKill(t *testing.T) {
	t.Parallel()
	fx, e, c, file := writing(t)
	done := completed(t, c.ok("computer.workspace.edit", c.edit("status.txt", digest(before), "draft", "published"), operation), "status.txt")
	content(t, file, after)
	e.kill(t)

	second, next := again(t, fx)
	kept := completed(t, next.receipt(operation, "status.txt"), "status.txt")
	// The receipt still names the run that made the change.
	if kept.Origin != done.Origin {
		t.Fatalf("the receipt changed its origin: %+v, was %+v", kept.Origin, done.Origin)
	}
	unrepeated(t, next, file)
	// The refused repeat did not disturb the stored receipt.
	second.kill(t)
	_, last := again(t, fx)
	completed(t, last.receipt(operation, "status.txt"), "status.txt")
	fx.absent(t, "status = draft", "status = published")
}

// The engine dies as soon as the file changes and before its answer is read.
// The next run holds the receipt, or says it does not know, or does not start at
// all over a record it was still writing; it never applies the operation a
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

	if len(staged(t, fx)) != 0 {
		// The kill fell inside the write of the receipt: the case below.
		refusesOverAStage(t, fx)
		content(t, file, after)
		return
	}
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
	content(t, file, after)
	unrepeated(t, next, file)
}

// staged lists the journal writer's leftover temporaries.
func staged(t *testing.T, fx *fixture) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(fx.profile, "computer", "mutations"))
	must(t, err)
	var found []string
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			found = append(found, entry.Name())
		}
	}
	return found
}

func refusesOverAStage(t *testing.T, fx *fixture) {
	t.Helper()
	said := fx.refusesToStart(t)
	for _, code := range []string{"FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED", "COMPUTER_MUTATION_STORE_NOT_SETTLED"} {
		if !strings.Contains(said, code) {
			t.Fatalf("the refusal does not name %s: %s", code, said)
		}
	}
	t.Logf("the engine refuses to start over %v", staged(t, fx))
}

// A kill inside the journal's own write leaves its temporary behind. The engine
// then refuses the fresh start, and keeps refusing: nothing removes the file.
// This records what the engine does today; the temporary is planted, because the
// moment cannot be hit on demand.
func TestALeftoverJournalTemporaryStopsTheNextStart(t *testing.T) {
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
	refusesOverAStage(t, fx)
	refusesOverAStage(t, fx)
	content(t, file, after)
}
