package edit

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestObserveReadsTheRecordBeforeAnyObserver(t *testing.T) {
	cause := errors.New("cause")
	durable := &repo.SettingsAnswer{Phase: "completed", Publication: "durable", Response: "response"}
	for _, test := range []struct {
		name     string
		set      func(*probe)
		calls    []string
		want     error
		response any
	}{
		{"unreadable", func(p *probe) { p.read = cause }, []string{"read"}, errInvalid, nil},
		{"crossed", func(p *probe) { p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsCrossed} }, []string{"read"}, errInvalid, nil},
		{"pending", func(p *probe) { p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsPending} }, []string{"read"}, errBusy, nil},
		{"refused before the engine", func(p *probe) {
			p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsReadable, Failure: cause}
		}, []string{"read"}, cause, nil},
		{"retained", func(p *probe) {
			p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsReadable, Observer: retained{p}}
		}, []string{"read", "observe", "settle"}, nil, "response"},
		{"retained undurable", func(p *probe) {
			p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsReadable, Observer: retained{p}}
			p.answer = &repo.SettingsAnswer{Phase: "completed", Publication: "memory_only", Response: "response"}
		}, []string{"read", "observe"}, nil, "response"},
		{"retained failure", func(p *probe) {
			p.record = repo.SettingsRecord{Found: true, Read: ledger.SettingsReadable, Observer: retained{p}}
			p.observe = cause
		}, []string{"read", "observe"}, cause, nil},
		// A rejoin has no record to settle.
		{"rejoin", func(*probe) {}, []string{"read", "reader", "observe"}, nil, "response"},
		{"rejoin refused", func(p *probe) { p.observer = cause }, []string{"read", "reader"}, cause, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &probe{answer: durable}
			test.set(p)
			out, err := p.service().Observe(context.Background(), ObserveQuery{OperationID: "op", Workspace: "work", Path: "note.md", Generation: 3})
			var response any
			if out != nil {
				response = out.Response
			}
			if err != test.want || response != test.response || !slices.Equal(p.calls, test.calls) {
				t.Fatal(out, err, p.calls)
			}
			if len(p.settled) == 1 && p.settled[0] != (ledger.Edit{Workspace: "work", Path: "note.md", Generation: 3}) {
				t.Fatal("settled another identity", p.settled)
			}
		})
	}
}
