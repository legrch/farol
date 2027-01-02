package edit

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

var editObservation = capabilityport.EditObservation{
	WorkspaceID:  "work",
	RelativePath: "note.md",
}

func TestObserveReadsTheRecordBeforeAnyObserver(t *testing.T) {
	cause := errors.New("cause")
	kept := func(p *editProbe) {
		p.record = repoport.SettingsRecord{
			Found:    true,
			Read:     ledger.SettingsReadable,
			Observer: editRetained{p},
		}
	}
	for _, test := range []struct {
		name  string
		set   func(*editProbe)
		calls []string
		said  string
		none  bool
	}{
		{"unreadable", func(p *editProbe) { p.read = cause }, []string{"read"}, invalidCode, true},
		{"crossed", func(p *editProbe) {
			p.record = repoport.SettingsRecord{
				Found: true,
				Read:  ledger.SettingsCrossed,
			}
		}, []string{"read"}, invalidCode, true},
		{"pending", func(p *editProbe) {
			p.record = repoport.SettingsRecord{
				Found: true,
				Read:  ledger.SettingsPending,
			}
		}, []string{"read"}, busyCode, true},
		{"refused before the engine", func(p *editProbe) {
			p.record = repoport.SettingsRecord{
				Found:   true,
				Read:    ledger.SettingsReadable,
				Failure: cause,
			}
		}, []string{"read"}, "cause", true},
		{"retained", kept, []string{"read", "observe", "settle"}, "", false},
		{"retained undurable", func(p *editProbe) { kept(p); p.answer = editCompleted("memory_only") }, []string{"read", "observe"}, "", false},
		{"retained failure", func(p *editProbe) { kept(p); p.observe = cause }, []string{"read", "observe"}, "cause", true},
		{"retained crossed", func(p *editProbe) { kept(p); p.answer.ComputerGeneration = 4 }, []string{"read", "observe"}, crossedCode, true},
		// A rejoin has no record to settle.
		{"rejoin", func(*editProbe) {}, []string{"read", "reader", "observe"}, "", false},
		{"rejoin refused", func(p *editProbe) { p.observer = cause }, []string{"read", "reader"}, "cause", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &editProbe{answer: editCompleted("durable")}
			test.set(p)
			out, err := p.service().Observe(context.Background(), capabilityport.SettingsEditsObserveParams{
				Selected:    editSelected,
				Observation: editObservation,
			})
			if editSaid(err) != test.said || (out == nil) != test.none || out != nil && out != p.answer || !slices.Equal(p.calls, test.calls) {
				t.Fatal(out, err, p.calls)
			}
			if len(p.settled) == 1 && p.settled[0] != (ledger.Edit{
				Workspace:  "work",
				Path:       "note.md",
				Generation: 3,
			}) {
				t.Fatal("settled another identity", p.settled)
			}
		})
	}
}

func TestObserveRefusesWhatHasNoForm(t *testing.T) {
	for name, change := range map[string]func(*mutation.SettingsSelection, *capabilityport.EditObservation){
		"operation": func(s *mutation.SettingsSelection, _ *capabilityport.EditObservation) { s.OperationID = "" },
		"workspace": func(_ *mutation.SettingsSelection, o *capabilityport.EditObservation) { o.WorkspaceID = "" },
		"no path":   func(_ *mutation.SettingsSelection, o *capabilityport.EditObservation) { o.RelativePath = "" },
		"long path": func(_ *mutation.SettingsSelection, o *capabilityport.EditObservation) {
			o.RelativePath = strings.Repeat("p", 4097)
		},
		"generation": func(s *mutation.SettingsSelection, _ *capabilityport.EditObservation) {
			s.ComputerGeneration = 9007199254740992
		},
	} {
		p, s, o := &editProbe{}, editSelected, editObservation
		change(&s, &o)
		if out, err := p.service().Observe(context.Background(), capabilityport.SettingsEditsObserveParams{
			Selected:    s,
			Observation: o,
		}); out != nil || editSaid(err) != invalidCode || len(p.calls) != 0 {
			t.Error(name, out, err, p.calls)
		}
	}
}
