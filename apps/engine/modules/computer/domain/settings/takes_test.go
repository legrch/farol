package settings

import (
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// takings are documents made of rich, by what each of them does to it.
type takings struct {
	d         *document.Object
	renamed   *document.Object
	removed   *document.Object
	empty     *document.Object
	read      *document.Object
	silent    *document.Object
	fewer     *document.Object
	forgotten *document.Object
	another   *document.Object
	updated   *document.Object
	unnamed   *document.Object
	unchecked *document.Object
	broken    *document.Object
}

func takingsOf(t *testing.T) takings {
	t.Helper()
	d := rich(t)
	forgotten, err := ClearHost(d)
	if err != nil {
		t.Fatal(err)
	}
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	return takings{
		d:       d,
		renamed: d.With("computer.name", "Desk"),
		// Another folder stays beside the commands.
		removed:   d.With("computer.workspaces", []any{folder.With("workspaceId", "00000000-0000-4000-8000-0000000000bb").With("root", "/other")}),
		empty:     d.With("computer.workspaces", []any{}),
		read:      refolded(d, "access", "read"),
		silent:    d.With("computer.commands", "none"),
		fewer:     d.With("computer.commands", "verification"),
		forgotten: forgotten,
		another:   d.With("nativeHosts.codex.executablePath", "/opt/another"),
		updated:   d.With("nativeHosts.codex.version", "0.154.0"),
		unnamed:   refolded(d, "rootIdentity", nil),
		// A rename ends a check, which is nothing that the owner chose.
		unchecked: d.With("computer.name", "Desk").With("setup.computer.verified", nil),
		// Not a settings document, so no reduction can be laid over it.
		broken: d.With("schema", 2.0),
	}
}

// crowded has more exclusions than one narrowing holds.
func crowded(d *document.Object) *document.Object {
	paths := []any{}
	for i := range 33 {
		paths = append(paths, docRoot+"/"+strconv.Itoa(i))
	}
	return refolded(d, "excludedPaths", paths)
}

func TestTakesAwayCountsWhateverElseIsGiven(t *testing.T) {
	m := takingsOf(t)
	full := crowded(m.d)
	for name, row := range map[string]struct {
		before    *document.Object
		candidate *document.Object
		want      bool
	}{
		"the same":                    {m.d, m.d, false},
		"the same, too many to weigh": {full, crowded(m.d), false},
		"too many, then renamed":      {full, full.With("computer.name", "Desk"), true},
		"a name":                      {m.d, m.renamed, false},
		"a folder replaced":           {m.d, m.removed, true},
		"no folder left":              {m.d, m.empty, true},
		"no folder left, then none":   {m.empty, m.empty.With("computer.commands", "none"), true},
		"fewer commands":              {m.d, m.fewer, true},
		"more commands":               {m.fewer, m.d, false},
		"Codex forgotten":             {m.d, m.forgotten, true},
		"Codex forgotten, unrouted":   {m.d.With("nativeHosts.taskRoute", nil), m.forgotten, true},
		"Codex chosen":                {m.forgotten, m.d, false},
		"read only":                   {m.d, m.read, true},
		"writing given":               {m.read, m.d, false},
	} {
		if got := TakesAway(row.before, row.candidate); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestOnlyTakesGivesNothingBeside(t *testing.T) {
	m := takingsOf(t)
	full := crowded(m.d)
	unrouted := m.d.With("nativeHosts.taskRoute", nil)
	for name, row := range map[string]struct {
		before    *document.Object
		candidate *document.Object
		want      bool
	}{
		"the same":                         {m.d, m.d, false},
		"read only":                        {m.d, m.read, true},
		"writing given":                    {m.read, m.d, false},
		"a folder replaced":                {m.d, m.removed, false},
		"no folder left":                   {m.d, m.empty, true},
		"commands with no folder left":     {m.empty, m.empty.With("computer.commands", "none"), true},
		"a folder saved without identity":  {m.unnamed, refolded(m.unnamed, "access", "read"), true},
		"more exclusions than a narrowing": {full, full.With("computer.commands", "none"), true},
		"exclusions past one narrowing":    {m.d, full, false},
		"read only and renamed":            {m.d, m.read.With("computer.name", "Desk"), false},
		"Codex forgotten":                  {unrouted, unrouted.With("nativeHosts.codex", nil), true},
		"Codex forgotten with its route":   {m.d, m.d.With("nativeHosts.codex", nil).With("nativeHosts.taskRoute", nil), true},
		"Codex changed and writing taken":  {m.d, m.read.With("nativeHosts.codex.executablePath", "/opt/another"), false},
		"the route taken alone":            {m.d, unrouted, true},
	} {
		if got := OnlyTakes(row.before, row.candidate); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestSameChoiceHoldsOnlyWhatWasHeld(t *testing.T) {
	m := takingsOf(t)
	for name, row := range map[string]struct {
		before *document.Object
		after  *document.Object
		want   bool
	}{
		"the same":     {m.d, m.d, true},
		"forgotten":    {m.d, m.forgotten, true},
		"none at all":  {m.forgotten, m.forgotten, true},
		"a proof gone": {m.d, m.d.With("nativeHosts.codex.taskSource", nil), true},
		"chosen":       {m.forgotten, m.d, false},
		"another":      {m.d, m.another, false},
		"updated":      {m.d, m.updated, false},
	} {
		if got := sameChoice(row.before, row.after); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestTakenByChoiceLeavesALostCheck(t *testing.T) {
	m := takingsOf(t)
	if !TakesAway(m.d, m.unchecked) {
		t.Fatal("a lost check takes something away")
	}
	for name, row := range map[string]struct {
		before    *document.Object
		candidate *document.Object
		want      bool
	}{
		"the same":            {m.d, m.d, false},
		"a lost check":        {m.d, m.unchecked, false},
		"a folder removed":    {m.d, m.empty, true},
		"Codex forgotten":     {m.d, m.forgotten, true},
		"writing given":       {m.read, m.d, false},
		"cannot be laid over": {m.broken, m.broken.With("setup.computer.verified", nil), true},
	} {
		if got := TakenByChoice(row.before, row.candidate); got != row.want {
			t.Error(name, got)
		}
	}
}

func TestAReductionIsWhatItLeavesOfADocument(t *testing.T) {
	m := takingsOf(t)
	chosen := Reduction{
		Before:  m.d,
		Lowered: m.read,
	}
	whole := Reduction{Lowered: m.read}
	unknown := Reduction{}
	for name, row := range map[string]struct {
		taken Reduction
		saved *document.Object
		want  *document.Object
		takes bool
	}{
		"not saved":               {chosen, m.d, m.read, true},
		"saved":                   {chosen, m.read, m.read, false},
		"saved beside another":    {chosen, m.read.With("computer.name", "Desk"), m.read.With("computer.name", "Desk"), false},
		"without Before":          {whole, m.d, m.read, true},
		"without Before, saved":   {whole, m.read, m.read, false},
		"without Before, renamed": {whole, m.read.With("computer.commands", "none"), m.read, false},
		"unknown":                 {unknown, m.d, nil, true},
		"cannot be laid over":     {chosen, m.broken, nil, true},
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
	m := takingsOf(t)
	chosen := Reduction{
		Before:  m.d,
		Lowered: m.read,
	}
	for name, row := range map[string]struct {
		a    Reduction
		b    Reduction
		want bool
	}{
		"itself": {chosen, chosen, true},
		"over another document": {chosen, Reduction{
			Before:  m.renamed,
			Lowered: m.renamed.With("computer.workspaces", m.read.List("computer.workspaces")),
		}, true},
		"more taken": {chosen, Reduction{
			Before:  m.d,
			Lowered: m.empty,
		}, false},
		"less taken": {Reduction{
			Before:  m.d,
			Lowered: m.empty,
		}, chosen, false},
		"both unknown":          {Reduction{}, Reduction{}, true},
		"one unknown":           {Reduction{}, chosen, false},
		"the other unknown":     {chosen, Reduction{}, false},
		"one without Before":    {chosen, Reduction{Lowered: m.read}, false},
		"both without Before":   {Reduction{Lowered: m.read}, Reduction{Lowered: m.read}, true},
		"other documents whole": {Reduction{Lowered: m.read}, Reduction{Lowered: m.empty}, false},
		"cannot be laid over": {Reduction{
			Before:  m.broken,
			Lowered: m.read,
		}, Reduction{
			Before:  m.broken,
			Lowered: m.read,
		}, false},
	} {
		if got := row.a.Same(row.b); got != row.want {
			t.Error(name, got)
		}
	}
}
