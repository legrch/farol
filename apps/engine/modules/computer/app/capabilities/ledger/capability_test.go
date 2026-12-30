package ledger

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestRecordsNeedEveryPort(t *testing.T) {
	h := newHarness(t)
	claim := func(string) error { return nil }
	if _, err := New[*fileAttempt, *processAttempt, *fileAttempt](Dependencies{Claims: h.claims, Staging: h.staging.ports()}, claim); err != errDependencies {
		t.Fatal("missing gate accepted", err)
	}
	if _, err := New[*fileAttempt, *processAttempt, *fileAttempt](Dependencies{Gate: h.gate, Claims: h.claims, Staging: h.staging.ports()}, nil); err != errDependencies {
		t.Fatal("missing claim accepted", err)
	}
	if (*Fields[*fileAttempt, *processAttempt, *fileAttempt])(nil).Entry() != (ledger.Entry{Missing: true}) {
		t.Fatal("absent record is not missing")
	}
}
