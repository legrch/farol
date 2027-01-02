package disk

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access/internal/fault"
)

func TestTheStopLedgerIsReplacedOnlyOverTheBytesThatWereRead(t *testing.T) {
	d := opened(t)
	if present, err := d.StopWitness(); err != nil || present {
		t.Fatal("a witness before any write", err)
	}
	if err := d.BeginStopLedger([]byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateStopLedger([]byte("second"), Digest([]byte("other"))); err == nil || fault.OutcomeUnknown(err) {
		t.Fatal("replaced bytes that were not read", err)
	}
	if err := d.UpdateStopLedger([]byte("second"), Digest([]byte("first"))); err != nil {
		t.Fatal(err)
	}
	raw, err := d.ReadStopLedger()
	if present, witnessErr := d.StopWitness(); err != nil || witnessErr != nil || !present || string(raw) != "second" {
		t.Fatal("stored ledger", string(raw), err, witnessErr)
	}
}
