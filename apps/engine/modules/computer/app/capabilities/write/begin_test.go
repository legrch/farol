package write

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// heldEngine answers only whether the journal refused it as held.
type heldEngine struct {
	capabilityport.MutationAttempt
	held bool
}

func (e heldEngine) RefusedAsHeld() bool { return e.held }

func begin(t *testing.T, c *Capability, operation string) capabilityport.StartedWrite {
	t.Helper()
	started, err := c.Begin(context.Background(), capabilityport.WriteAttempt{
		OperationID: operation,
		Workspace:   "work",
		Path:        "note.md",
		Generation:  7,
	})
	if err != nil {
		t.Fatal(err)
	}
	return started
}

func TestBeginAdmitsAndClaimsOnce(t *testing.T) {
	l := newLedger()
	c := over(l)
	begin(t, c, "op")
	r := l.records["op"]
	if !r.pending || r.attempt.Workspace() != "work" || r.attempt.Path() != "note.md" || r.attempt.Generation() != 7 || len(l.claims) != 1 {
		t.Fatal("admission", r, l.claims)
	}
	started, err := c.Begin(context.Background(), capabilityport.WriteAttempt{OperationID: "op"})
	requireCode(t, err, "WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
	if started != nil || len(l.claims) != 1 || l.records["op"] != r {
		t.Fatal("a consumed operation was admitted again")
	}
}

func TestBeginFinishesARefusedClaim(t *testing.T) {
	l := newLedger()
	l.claim = errors.New("claimed")
	started, err := over(l).Begin(context.Background(), capabilityport.WriteAttempt{OperationID: "op"})
	if r := l.records["op"]; started != nil || err != l.claim || r.pending || !r.settled || r.failure != l.claim || !r.attempt.Unran() {
		t.Fatal("a refused claim stayed open", err)
	}
}

// An engine that ran nothing leaves nothing to settle and reads as earlier.
func TestFinishKeepsTheEngineAndItsOutcome(t *testing.T) {
	failed := errors.New("failed")
	for name, tc := range map[string]struct {
		held    bool
		settled bool
		want    bool
	}{
		"settled": {settled: true, want: true},
		"open":    {},
		"held":    {held: true, want: true},
	} {
		l := newLedger()
		begin(t, over(l), "op").Finish(capabilityport.WriteFinishParams{
			Engine:  heldEngine{held: tc.held},
			Err:     failed,
			Settled: tc.settled,
		})
		if r := l.records["op"]; r.pending || r.settled != tc.want || r.failure != failed || r.attempt.Unran() || r.attempt.Earlier() != tc.held {
			t.Fatal(name, r)
		}
	}
}
