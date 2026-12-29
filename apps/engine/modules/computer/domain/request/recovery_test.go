package request

import (
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func TestOutstanding(t *testing.T) {
	read := &Asked{Kind: "access", Input: []byte(`{"workspaceId":"one","access":"read"}`)}
	write := &Asked{Kind: "access", Input: []byte(`{"workspaceId":"one","access":"write"}`)}
	remove := &Asked{Kind: "remove", Input: []byte(`{"workspaceId":"one"}`)}
	rename := &Asked{Kind: "rename", Input: []byte(`{"name":"a"}`)}
	all := &access.Request{WorkspaceID: "one", Access: "read", Commands: "none", GitHistoryApproved: new(false)}
	lost := &Receipt{Status: "unknown"}
	saved := &Receipt{Status: "done", Withheld: new(false)}
	held := &Receipt{Status: "done", Withheld: new(true)}
	ordinary := func(a *Asked, r *Receipt) Operation { return Operation{Change: a, Receipt: r} }
	guide := func(q *access.Request, state, step string) Operation {
		op := Operation{Guide: q}
		if state != "" {
			op.Receipt = &Receipt{Status: "done", Guide: &access.Answer{State: state, Step: step}}
		}
		return op
	}
	failed := guide(all, "failed", "access")
	pending := Operation{Guide: all, Receipt: lost}
	renamed := ordinary(rename, saved)
	removed := ordinary(remove, lost)
	grant := guide(&access.Request{WorkspaceID: "one", Access: "write"}, "done", "")
	const three = "access commands history"
	for name, tc := range map[string]struct {
		ops  []Operation
		want string
	}{
		"all three before dispatch":           {[]Operation{guide(all, "", "")}, three},
		"each kept on failed save":            {[]Operation{failed, ordinary(rename, held)}, three},
		"read only":                           {[]Operation{guide(&access.Request{WorkspaceID: "one", Access: "read"}, "", "")}, "access"},
		"commands off":                        {[]Operation{guide(&access.Request{WorkspaceID: "one", Commands: "none"}, "", "")}, "commands"},
		"history off":                         {[]Operation{guide(&access.Request{WorkspaceID: "one", GitHistoryApproved: new(false)}, "", "")}, "history"},
		"never a grant":                       {[]Operation{guide(&access.Request{WorkspaceID: "one", Access: "write", Commands: "workspace", GitHistoryApproved: new(true)}, "", ""), ordinary(write, lost)}, ""},
		"new choice in one scope":             {[]Operation{failed, grant}, "commands history"},
		"history and commands across folders": {[]Operation{failed, guide(&access.Request{WorkspaceID: "two", Commands: "workspace", GitHistoryApproved: new(true)}, "done", "")}, "access history"},
		"pending before other guide":          {[]Operation{pending, grant}, three},
		"pending before another change":       {[]Operation{pending, renamed}, three},
		"late done":                           {[]Operation{guide(all, "done", "")}, ""},
		"late unknown":                        {[]Operation{guide(all, "unknown", "access")}, three},
		"answer then owner":                   {[]Operation{guide(all, "unknown", "access"), renamed}, ""},
		"not run":                             {[]Operation{{Guide: all, Receipt: &Receipt{Status: "refused", Unrun: true}}, ordinary(remove, &Receipt{Status: "refused", Unrun: true})}, ""},
		"unavailable":                         {[]Operation{{Guide: all, Receipt: &Receipt{Status: "refused", Code: "SETTINGS_UNAVAILABLE"}}}, three},
		"invalid":                             {[]Operation{{Guide: all, Receipt: &Receipt{Status: "refused", Code: "SETTINGS_INPUT_INVALID"}}}, ""},
		"lost":                                {[]Operation{removed, ordinary(read, lost)}, "remove access"},
		"asked again":                         {[]Operation{removed, ordinary(read, lost), ordinary(read, held)}, "remove"},
		"keep":                                {[]Operation{failed, ordinary(&Asked{Kind: "keep", Input: []byte("{}")}, saved)}, ""},
		"confirmed refusal":                   {[]Operation{ordinary(remove, &Receipt{Status: "refused", Withheld: new(false)})}, ""},
		"engine holds":                        {[]Operation{ordinary(remove, &Receipt{Status: "refused", Withheld: new(true)}), ordinary(read, &Receipt{Status: "unknown", Withheld: new(true)})}, "remove access"},
		"answered unknown":                    {[]Operation{ordinary(remove, &Receipt{Status: "unknown", Withheld: new(false)})}, ""},
		"refused rename":                      {[]Operation{removed, ordinary(rename, &Receipt{Status: "refused"})}, "remove"},
		"saved addition":                      {[]Operation{removed, {Add: true, Receipt: saved}}, ""},
		"verify and lost addition":            {[]Operation{removed, {Verify: true, Receipt: saved}, {Add: true, Receipt: lost}}, "remove"},
		"lost choice or check":                {[]Operation{{Codex: true, Receipt: lost}}, "clearCodexRoute"},
		"failed probe":                        {[]Operation{removed, {Codex: true, Receipt: &Receipt{Status: "done", CodexError: "failure", Withheld: new(false)}}}, "remove"},
		"found":                               {[]Operation{removed, {Codex: true, Receipt: saved}}, ""},
		"chosen again":                        {[]Operation{{Codex: true, Receipt: lost}, {Codex: true, Receipt: held}}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for i := range tc.ops {
				op := &tc.ops[i]
				op.ID, op.Engine, op.Sent = fmt.Sprint(i), 1, uint32(i*2+1)
				if op.Guide != nil {
					q := *op.Guide
					q.OperationID = op.ID
					op.Guide = &q
				}
				if op.Receipt != nil {
					r := *op.Receipt
					r.Answered = op.Sent + 1
					if r.Guide != nil {
						g := *r.Guide
						g.OperationID = op.ID
						r.Guide = &g
					}
					op.Receipt = &r
				}
			}
			left, unknown := Outstanding(tc.ops, false)
			var kinds []string
			for _, a := range left {
				kinds = append(kinds, a.Kind)
			}
			if unknown || strings.Join(kinds, " ") != tc.want {
				t.Errorf("left %v, unreadable %t", kinds, unknown)
			}
		})
	}
}

func TestOnlyAnEndedRequestCanBeSettled(t *testing.T) {
	first := Operation{ID: "first", Engine: 1, Sent: 1, Change: &Asked{Kind: "commands", Input: []byte(`{"commands":"none"}`)}, Receipt: &Receipt{Status: "unknown", Answered: 5}}
	later := Operation{ID: "next", Engine: 1, Sent: 2, Change: &Asked{Kind: "rename", Input: []byte(`{"name":"new"}`)}, Receipt: &Receipt{Status: "done", Answered: 3, Withheld: new(false)}}
	check := func(want int) {
		t.Helper()
		if left, unknown := Outstanding([]Operation{first, later}, false); unknown || len(left) != want {
			t.Fatalf("left %v, unreadable %v", left, unknown)
		}
	}
	check(1)
	first.Change = nil
	first.Guide = &access.Request{OperationID: "first", WorkspaceID: "one", Access: "read"}
	later.Engine = 2
	check(0)
	later.Engine = 1
	for _, state := range []string{"busy", "refused", "done", "failed"} {
		for _, step := range []string{"verify", "check", "start", ""} {
			if state == "failed" && step == "" {
				continue
			}
			first.Receipt = &Receipt{Answered: 5, Status: "done", Guide: &access.Answer{OperationID: "first", State: state, Step: step}}
			check(0)
		}
	}
}

func TestAnObservationMustNameTheSameOperation(t *testing.T) {
	op := Operation{ID: "first", Engine: 1, Sent: 1, Guide: &access.Request{OperationID: "first", WorkspaceID: "folder", Access: "read"},
		Receipt: &Receipt{Status: "done", Answered: 2, Guide: &access.Answer{OperationID: "other", State: "done"}}}
	if _, unknown := Outstanding([]Operation{op}, false); !unknown {
		t.Fatal("a crossed observation settled the guide")
	}
	op.Receipt.Guide.OperationID = "first"
	if left, unknown := Outstanding([]Operation{op}, false); unknown || len(left) != 0 {
		t.Fatal(left, unknown)
	}
}

func TestUnreadableEvidenceAndOverflow(t *testing.T) {
	op := Operation{ID: "a", Engine: 1, Sent: 1, Change: &Asked{Kind: "commands", Input: []byte(`{"commands":"none"}`)}}
	for _, bad := range []Operation{{}, {ID: "b", Engine: 1, Sent: 2}, {ID: "b", Engine: 1, Sent: 2, Change: &Asked{Kind: "remove", Input: []byte("{")}}, op} {
		if _, unknown := Outstanding([]Operation{op, bad}, false); !unknown {
			t.Errorf("ignored %+v", bad)
		}
	}
	if _, unknown := Outstanding([]Operation{op}, true); !unknown {
		t.Error("overflow granted")
	}
	op.Change = &Asked{Kind: "keep", Input: []byte("{}")}
	op.Receipt = &Receipt{Answered: 2, Status: "done", Withheld: new(false)}
	if _, unknown := Outstanding([]Operation{op}, true); unknown {
		t.Error("owner did not settle overflow")
	}
}
