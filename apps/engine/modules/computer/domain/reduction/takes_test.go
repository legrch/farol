package reduction

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func TestOnlyTakesGivesNothingBeside(t *testing.T) {
	m := documentfixture.TakingsOf(t, settings.ClearHost)
	full := documentfixture.Crowded(m.D)
	unrouted := m.D.With("nativeHosts.taskRoute", nil)
	for name, row := range map[string]struct {
		before    *document.Object
		candidate *document.Object
		want      bool
	}{
		"the same":                         {m.D, m.D, false},
		"read only":                        {m.D, m.Read, true},
		"writing given":                    {m.Read, m.D, false},
		"a folder replaced":                {m.D, m.Removed, false},
		"no folder left":                   {m.D, m.Empty, true},
		"commands with no folder left":     {m.Empty, m.Empty.With("computer.commands", "none"), true},
		"a folder saved without identity":  {m.Unnamed, documentfixture.Refolded(m.Unnamed, "access", "read"), true},
		"more exclusions than a narrowing": {full, full.With("computer.commands", "none"), true},
		"exclusions past one narrowing":    {m.D, full, false},
		"read only and renamed":            {m.D, m.Read.With("computer.name", "Desk"), false},
		"Codex forgotten":                  {unrouted, unrouted.With("nativeHosts.codex", nil), true},
		"Codex forgotten with its route":   {m.D, m.D.With("nativeHosts.codex", nil).With("nativeHosts.taskRoute", nil), true},
		"Codex changed and writing taken":  {m.D, m.Read.With("nativeHosts.codex.executablePath", "/opt/another"), false},
		"the route taken alone":            {m.D, unrouted, true},
	} {
		if got := OnlyTakes(row.before, row.candidate); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestSameChoiceHoldsOnlyWhatWasHeld(t *testing.T) {
	m := documentfixture.TakingsOf(t, settings.ClearHost)
	for name, row := range map[string]struct {
		before *document.Object
		after  *document.Object
		want   bool
	}{
		"the same":     {m.D, m.D, true},
		"forgotten":    {m.D, m.Forgotten, true},
		"none at all":  {m.Forgotten, m.Forgotten, true},
		"a proof gone": {m.D, m.D.With("nativeHosts.codex.taskSource", nil), true},
		"chosen":       {m.Forgotten, m.D, false},
		"another":      {m.D, m.Another, false},
		"updated":      {m.D, m.Updated, false},
	} {
		if got := sameChoice(row.before, row.after); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestTakenByChoiceLeavesALostCheck(t *testing.T) {
	m := documentfixture.TakingsOf(t, settings.ClearHost)
	if !settings.TakesAway(m.D, m.Unchecked) {
		t.Fatal("a lost check takes something away")
	}
	for name, row := range map[string]struct {
		before    *document.Object
		candidate *document.Object
		want      bool
	}{
		"the same":            {m.D, m.D, false},
		"a lost check":        {m.D, m.Unchecked, false},
		"a folder removed":    {m.D, m.Empty, true},
		"Codex forgotten":     {m.D, m.Forgotten, true},
		"writing given":       {m.Read, m.D, false},
		"cannot be laid over": {m.Broken, m.Broken.With("setup.computer.verified", nil), true},
	} {
		if got := TakenByChoice(row.before, row.candidate); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestAReductionIsWhatItLeavesOfADocument(t *testing.T) {
	m := documentfixture.TakingsOf(t, settings.ClearHost)
	chosen := Reduction{
		Before:  m.D,
		Lowered: m.Read,
	}
	whole := Reduction{Lowered: m.Read}
	unknown := Reduction{}
	for name, row := range map[string]struct {
		taken Reduction
		saved *document.Object
		want  *document.Object
		takes bool
	}{
		"not saved":               {chosen, m.D, m.Read, true},
		"saved":                   {chosen, m.Read, m.Read, false},
		"saved beside another":    {chosen, m.Read.With("computer.name", "Desk"), m.Read.With("computer.name", "Desk"), false},
		"without Before":          {whole, m.D, m.Read, true},
		"without Before, saved":   {whole, m.Read, m.Read, false},
		"without Before, renamed": {whole, m.Read.With("computer.commands", "none"), m.Read, false},
		"unknown":                 {unknown, m.D, nil, true},
		"cannot be laid over":     {chosen, m.Broken, nil, true},
	} {
		got := row.taken.left(row.saved)
		if (got == nil) != (row.want == nil) || got != nil && !document.Same(got, row.want) {
			t.Error(name, "leaves", got != nil)
		}
		if takes := row.taken.Takes(row.saved); takes != row.takes {
			t.Error(name, "takes", takes)
		}
	}
}

func TestReductionsAreTheSameByWhatTheyTake(t *testing.T) {
	m := documentfixture.TakingsOf(t, settings.ClearHost)
	chosen := Reduction{
		Before:  m.D,
		Lowered: m.Read,
	}
	for name, row := range map[string]struct {
		a    Reduction
		b    Reduction
		want bool
	}{
		"itself": {chosen, chosen, true},
		"over another document": {chosen, Reduction{
			Before:  m.Renamed,
			Lowered: m.Renamed.With("computer.workspaces", m.Read.List("computer.workspaces")),
		}, true},
		"more taken": {chosen, Reduction{
			Before:  m.D,
			Lowered: m.Empty,
		}, false},
		"less taken": {Reduction{
			Before:  m.D,
			Lowered: m.Empty,
		}, chosen, false},
		"both unknown":          {Reduction{}, Reduction{}, true},
		"one unknown":           {Reduction{}, chosen, false},
		"the other unknown":     {chosen, Reduction{}, false},
		"one without Before":    {chosen, Reduction{Lowered: m.Read}, false},
		"both without Before":   {Reduction{Lowered: m.Read}, Reduction{Lowered: m.Read}, true},
		"other documents whole": {Reduction{Lowered: m.Read}, Reduction{Lowered: m.Empty}, false},
		"cannot be laid over": {Reduction{
			Before:  m.Broken,
			Lowered: m.Read,
		}, Reduction{
			Before:  m.Broken,
			Lowered: m.Read,
		}, false},
	} {
		if got := row.a.Same(row.b); got != row.want {
			t.Error(name, got)
		}
	}
}
