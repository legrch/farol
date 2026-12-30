package process

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// storedOutputDouble answers every chunk read with the same stored bytes.
type storedOutputDouble struct {
	journalDouble
	stored []byte
	loads  int
}

func (s *storedOutputDouble) LoadProcessOutput(context.Context, mutation.Identity, string, []processdomain.OutputChunk) ([][]byte, error) {
	s.loads++
	return [][]byte{s.stored}, nil
}

// A released command is answered only with the published bytes: other stored
// bytes are an unknown outcome, and the store is not asked again.
func TestStoredReadRefusesAlteredJournalBytes(t *testing.T) {
	for name, tc := range map[string]struct {
		stored  string
		altered bool
	}{"published": {"out", false}, "altered": {"Out", true}} {
		h := newConnectorHarness(t)
		f := newOwnedFixture(t, []byte("out"), nil, true)
		completeOwned(t, f)
		p := Fixture{Origin: *f.s.connector, Service: f.s, Workspace: workspaceFixture(f.s, h.slot.lease.(*execution)), CollectionDone: make(chan struct{})}.Attempt()
		h.stage("operation", p, true)
		journal := &storedOutputDouble{stored: []byte(tc.stored)}
		h.d.Journal = journal
		c := NewConnector(h.d)
		result, err := f.s.capture(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		p.execution.Result = result
		c.release(p, "operation", strings.Repeat("c", 64), *result)
		if p.released == nil {
			t.Fatal(name, "output was not released")
		}
		out, err := For(c, h.slot, nil).Read(context.Background(), ReadQuery{OperationID: "operation", Request: OutputCommand{Handle: "owned-child"}})
		if !tc.altered {
			if err != nil || string(out.Window().Observation.Stdout) != "out" || journal.loads != 1 {
				t.Fatal(name, out, err, journal.loads)
			}
			continue
		}
		if failure := failureOf(t, err); failure.Code != "PROCESS_OUTCOME_UNKNOWN" || !failure.Unknown || out != nil || journal.loads != 1 {
			t.Fatal(name, failure, out, journal.loads)
		}
	}
}
