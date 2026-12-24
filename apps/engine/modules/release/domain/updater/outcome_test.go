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
