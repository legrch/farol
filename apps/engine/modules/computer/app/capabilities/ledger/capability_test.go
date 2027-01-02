package ledger

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestRecordsNeedEveryPort(t *testing.T) {
	h := newHarness(t)
	claim := func(string) error { return nil }
	if _, err := New[*fileAttempt, *processAttempt](Deps{
		Claims: h.claims,
		Ready:  h.probe.port(),
	}, consumeStub(claim)); err != errDependencies {
		t.Fatal("missing gate accepted", err)
	}
	if _, err := New[*fileAttempt, *processAttempt](Deps{
		Gate:   h.gate,
		Claims: h.claims,
		Ready:  h.probe.port(),
	}, nil); err != errDependencies {
		t.Fatal("missing claim accepted", err)
	}
	if (*row[*fileAttempt, *processAttempt])(nil).Entry() != (ledger.Entry{Missing: true}) {
		t.Fatal("absent record is not missing")
	}
}

type readyStub func() bool

func (f readyStub) Ready() bool {
	return f()
}

type revocationStub func() bool

func (f revocationStub) Unknown() bool {
	return f()
}

type consumeStub func(id string) error

func (f consumeStub) Consume(id string) error {
	return f(id)
}
