package custody

import (
	"reflect"
	"testing"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// An absent part of an answer stays absent on the wire, and every member of the
// recovery it can name arrives.
func TestAnAnswerIsSpelledAsTheWireDoes(t *testing.T) {
	state := wire.SettingsDocumentState{Sequence: "1", Served: "none"}
	got, err := call[wire.Empty]("Empty").Result(&computerv1.CustodyAnswer{Status: "refused", State: message(state)})
	if err != nil || !reflect.DeepEqual(got, wire.ComputerCustodyAnswer{Status: "refused", State: state}) {
		t.Fatal(got, err)
	}
	code, tunnel, stored := "CODE", "tunnel", false
	largest := ^uint64(0)
	full := shown(&computerv1.CustodyAnswer{Status: "unknown", Code: &code, Stored: &stored, State: message(state),
		Recovery: &computerv1.CustodyRecovery{Generation: largest, Revision: 2, TunnelId: &tunnel}})
	want := wire.ComputerCustodyAnswer{Status: "unknown", Code: &code, Stored: &stored, State: state,
		Recovery: &wire.ComputerCustodyRecovery{Generation: envelope.Decimal(largest), Revision: "2", TunnelId: &tunnel}}
	if !reflect.DeepEqual(full, want) {
		t.Fatalf("%+v", full)
	}
}
