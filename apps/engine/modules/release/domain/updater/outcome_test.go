package updater

import (
	"strings"
	"testing"
)

func TestPatternsAdmitOnlyTheReportedValues(t *testing.T) {
	for _, c := range []struct {
		value               string
		phase, code, opIDOK bool
	}{
		{"verified", true, true, false},
		{"rolled_back", true, true, false},
		{"", false, false, false},
		{"Verified", false, false, false},
		{"bad-phase", false, false, false},
		{"move_2", false, true, false},
		{"_leading", true, false, false},
		{strings.Repeat("a", 40), true, true, false},
		{strings.Repeat("a", 41), false, true, false},
		{strings.Repeat("a", 80), false, true, false},
		{strings.Repeat("a", 81), false, false, false},
		{strings.Repeat("1", 32), false, false, true},
		{strings.Repeat("a", 32), true, true, true},
		{strings.Repeat("A", 32), false, false, false},
		{strings.Repeat("1", 31), false, false, false},
		{strings.Repeat("g", 32), true, true, false},
	} {
		if Phase(c.value) != c.phase || Code(c.value) != c.code || ID(c.value) != c.opIDOK {
			t.Fatalf("%q: phase %v code %v id %v", c.value, Phase(c.value), Code(c.value), ID(c.value))
		}
	}
}

func TestOutcomesKeepTheOriginalTerminalTable(t *testing.T) {
	id := strings.Repeat("a", 32)
	other := strings.Repeat("b", 32)
	lost := Outcome{Kind: Unknown, Phase: "unknown", Code: "internal", OperationID: id}
	anonymous := Outcome{Kind: Unknown, Phase: "unknown", Code: "internal"}
	for name, c := range map[string]struct{ got, want Outcome }{
		"lost":                    {Lost(id), lost},
		"lost without id":         {Lost("not-hex"), anonymous},
		"lost empty":              {Lost(""), anonymous},
		"sent":                    {Sent(id, other, "refused", "update_busy"), Outcome{Kind: Refused, Phase: "refused", Code: "update_busy", OperationID: other}},
		"sent bad id":             {Sent(id, "x", "refused", "update_busy"), lost},
		"sent bad phase":          {Sent(id, other, "Refused", "update_busy"), lost},
		"sent bad code":           {Sent(id, other, "refused", ""), lost},
		"sent bad run id":         {Sent("x", "x", "refused", "c"), anonymous},
		"refusal":                 {Refusal(id, "prepared", "move_uncertain"), Outcome{Kind: Refused, Phase: "prepared", Code: "move_uncertain", OperationID: id}},
		"refusal bad id":          {Refusal("x", "prepared", "move_uncertain"), anonymous},
		"refusal bad phase":       {Refusal(id, "bad-phase", "c"), lost},
		"refusal empty code":      {Refusal(id, "prepared", ""), lost},
		"executed success":        {Executed(id, "verified", ""), Outcome{Kind: Succeeded, Phase: "verified", OperationID: id}},
		"executed code":           {Executed(id, "rolled_back", "target_verification"), Outcome{Kind: Refused, Phase: "rolled_back", Code: "target_verification", OperationID: id}},
		"executed bad code":       {Executed(id, "rolled_back", "Bad"), lost},
		"executed bad phase":      {Executed(id, "", ""), lost},
		"executed bad id":         {Executed("", "verified", ""), anonymous},
		"executed long phase":     {Executed(id, strings.Repeat("a", 41), ""), lost},
		"executed long code":      {Executed(id, "verified", strings.Repeat("a", 81)), lost},
		"executed boundary code":  {Executed(id, "verified", strings.Repeat("a", 80)), Outcome{Kind: Refused, Phase: "verified", Code: strings.Repeat("a", 80), OperationID: id}},
		"executed boundary phase": {Executed(id, strings.Repeat("a", 40), ""), Outcome{Kind: Succeeded, Phase: strings.Repeat("a", 40), OperationID: id}},
	} {
		if c.got != c.want {
			t.Fatalf("%s: got %+v want %+v", name, c.got, c.want)
		}
	}
}

// Code is the one rule for a refusal code: recovery and the frame protocol ask
// it too.
func TestCodeBoundaries(t *testing.T) {
	for value, want := range map[string]bool{
		"": false, "a": true, "a1_": true,
		strings.Repeat("a", 80): true, strings.Repeat("a", 81): false,
		"1code": false, "_code": false, "Code": false, "coDe": false,
		"code\n": false, "\ncode": false, "co-de": false, "codé": false,
	} {
		if Code(value) != want {
			t.Errorf("%q: %v", value, !want)
		}
	}
}

func TestReportedIsAClosedListOfPhases(t *testing.T) {
	for _, phase := range []string{"refused", "prepared", "predecessor_saved", "new_installed", "verified", "rollback_started", "rolled_back", "cancelled", "launch_requested", "completed", "cancel_launch_requested", "cancel_completed", "rollback_launch_requested", "rollback_completed"} {
		if !Reported(phase) || !Phase(phase) {
			t.Errorf("%q refused", phase)
		}
	}
	for _, phase := range []string{"", "unknown", "waiting_for_exit", "Prepared", "prepared\n", "rollback"} {
		if Reported(phase) {
			t.Errorf("%q reported", phase)
		}
	}
}

func TestKeepsTargetAsksOnlyWhatItNeeds(t *testing.T) {
	pair, yes, no := Entries{App: true, Previous: true}, true, false
	due := func(entries *Entries, matched *bool) Sight {
		return Sight{Phase: "rollback_started", Unqualified: true, Recover: true, Entries: entries, Matched: matched}
	}
	for name, c := range map[string]struct {
		seen Sight
		want Judgment
	}{
		"other phase":                      {Sight{Phase: "verified", Unqualified: true, Recover: true}, Unaffected},
		"qualified":                        {Sight{Phase: "rollback_started", Recover: true}, Unaffected},
		"not a recover":                    {Sight{Phase: "rollback_started", Unqualified: true}, Refuses},
		"not a recover with a proven pair": {Sight{Phase: "rollback_started", Unqualified: true, Entries: &pair, Matched: &yes}, Refuses},
		"entries unseen":                   {due(nil, nil), SeeEntries},
		"no app":                           {due(&Entries{Previous: true}, nil), Refuses},
		"no previous":                      {due(&Entries{App: true}, nil), Refuses},
		"staged":                           {due(&Entries{App: true, Previous: true, Staged: true}, nil), Refuses},
		"failed":                           {due(&Entries{App: true, Previous: true, Failed: true}, nil), Refuses},
		"rejected":                         {due(&Entries{App: true, Previous: true, Rejected: true}, nil), Refuses},
		"pair unseen":                      {due(&pair, nil), SeePair},
		"pair differs":                     {due(&pair, &no), Refuses},
		"pair matches":                     {due(&pair, &yes), Keeps},
	} {
		if got := KeepsTarget(c.seen); got != c.want {
			t.Errorf("%s: got %d want %d", name, got, c.want)
		}
	}
}
