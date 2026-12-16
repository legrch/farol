package ledger

import "testing"

func TestStagingEligible(t *testing.T) {
	confirmed := Process{Result: true, Service: true, Published: true, GroupConfirmed: true}
	with := func(edit func(*Process)) *Process { p := confirmed; edit(&p); return &p }
	for _, test := range []struct {
		name  string
		entry Entry
		want  bool
	}{
		{"missing", Entry{Missing: true, Phase: Settled}, false},
		{"settled file", Entry{Phase: Settled}, true},
		{"pending file", Entry{Phase: Pending}, false},
		{"unsettled file", Entry{Phase: Unsettled}, false},
		{"pending process", Entry{Phase: Pending, Process: &confirmed}, false},
		{"settled read-only process", Entry{Phase: Settled, Process: &confirmed}, true},
		{"unpublished", Entry{Phase: Settled, Process: with(func(p *Process) { p.Published = false })}, false},
		{"collection failed", Entry{Phase: Settled, Process: with(func(p *Process) { p.CollectionFailed = true })}, false},
		{"cancel unknown", Entry{Phase: Settled, Process: with(func(p *Process) { p.CancelUnknown = true })}, false},
		{"group unconfirmed", Entry{Phase: Settled, Process: with(func(p *Process) { p.GroupConfirmed = false })}, false},
		{"writable without descendants", Entry{Phase: Settled, Process: with(func(p *Process) { p.Write = true })}, false},
		{"writable with descendants", Entry{Phase: Settled, Process: with(func(p *Process) { p.Write, p.DescendantConfirmed = true, true })}, true},
		{"no result, failed before engine", Entry{Phase: Settled, Failed: true, Process: &Process{}}, true},
		{"no result, engine built", Entry{Phase: Settled, Failed: true, Process: &Process{Service: true}}, false},
		{"no result, no failure", Entry{Phase: Settled, Process: &Process{}}, false},
	} {
		if got := StagingEligible(test.entry); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}

func TestCleanupEligible(t *testing.T) {
	readOnly := &Process{Result: true, Published: true, GroupConfirmed: true}
	gone := &Process{Result: true, Published: true, GroupConfirmed: true, DescendantConfirmed: true}
	for _, test := range []struct {
		name  string
		entry Entry
		own   bool
		want  bool
	}{
		{"unsettled", Entry{Phase: Unsettled}, false, false},
		{"settled file", Entry{Phase: Settled}, true, true},
		{"foreign read-only process", Entry{Phase: Settled, Process: readOnly}, false, true},
		{"own read-only process", Entry{Phase: Settled, Process: readOnly}, true, false},
		{"own process, descendants gone", Entry{Phase: Settled, Process: gone}, true, true},
		{"own process without result", Entry{Phase: Settled, Failed: true, Process: &Process{}}, true, true},
	} {
		if got := CleanupEligible(test.entry, test.own); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}

func TestProcessSettled(t *testing.T) {
	settled := &Process{Published: true}
	for _, test := range []struct {
		name  string
		entry Entry
		want  bool
	}{
		{"settled", Entry{Phase: Settled, Process: settled}, true},
		{"missing", Entry{Missing: true}, false},
		{"file", Entry{Phase: Settled}, false},
		{"unsettled", Entry{Phase: Unsettled, Process: settled}, false},
		{"unpublished", Entry{Phase: Settled, Process: &Process{}}, false},
		{"collection failed", Entry{Phase: Settled, Process: &Process{Published: true, CollectionFailed: true}}, false},
		{"cancel unknown", Entry{Phase: Settled, Process: &Process{Published: true, CancelUnknown: true}}, false},
	} {
		if got := ProcessSettled(test.entry); got != test.want {
			t.Fatal(test.name, got)
		}
	}
}
