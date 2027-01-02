package request

import (
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func ordinary(a *Asked, r *Receipt) Operation {
	kind := map[string]string{
		"access":   "computer.update-access",
		"remove":   "computer.remove-workspace",
		"rename":   "computer.rename",
		"exclude":  "computer.update-exclusions",
		"commands": "computer.update-commands",
		"keep":     "computer.keep-settings",
	}[a.Kind]
	body := fmt.Sprintf(`{"kind":"%s"}`, kind)
	if string(a.Input) != "{}" {
		body = fmt.Sprintf(`{"kind":"%s",%s`, kind, a.Input[1:])
	}
	return Operation{
		Effect: Effect{
			Command: body,
			Change: &authority.Change{
				Kind:  a.Kind,
				Input: a.Input,
			},
		},
		Receipt: r,
	}
}

func TestOutstanding(t *testing.T) {
	read := &Asked{
		Kind:  "access",
		Input: []byte(`{"workspaceId":"one","access":"read"}`),
	}
	write := &Asked{
		Kind:  "access",
		Input: []byte(`{"workspaceId":"one","access":"write"}`),
	}
	remove := &Asked{
		Kind:  "remove",
		Input: []byte(`{"workspaceId":"one"}`),
	}
	rename := &Asked{
		Kind:  "rename",
		Input: []byte(`{"name":"a"}`),
	}
	all := &access.Request{
		WorkspaceID:        "one",
		Access:             "read",
		Commands:           "none",
		GitHistoryApproved: new(false),
	}
	lost := &Receipt{Status: "unknown"}
	saved := &Receipt{
		Status:   "done",
		Withheld: new(false),
	}
	held := &Receipt{
		Status:   "done",
		Withheld: new(true),
	}
	add := Effect{
		Command: `{"kind":"computer.add-workspace","selectionId":"s"}`,
		Add:     &authority.Addition{SelectionID: "s"},
	}
	verify := Effect{
		Command: `{"kind":"computer.verify-workspace","workspaceId":"one"}`,
		Verify:  &authority.Verification{WorkspaceID: "one"},
	}
	codex := Effect{
		Command: `{"kind":"host.verify-codex"}`,
		Codex:   &settings.CodexChoice{},
	}
	guide := func(q *access.Request, state, step string) Operation {
		op := Operation{Guide: q}
		if state != "" {
			op.Receipt = &Receipt{
				Status: "done",
				Guide: &access.Answer{
					State: state,
					Step:  step,
				},
			}
		}
		return op
	}
	failed := guide(all, "failed", "access")
	pending := Operation{
		Guide:   all,
		Receipt: lost,
	}
	renamed := ordinary(rename, saved)
	removed := ordinary(remove, lost)
	grant := guide(&access.Request{
		WorkspaceID: "one",
		Access:      "write",
	}, "done", "")
	exclude := func(folder, path string, r *Receipt) Operation {
		return ordinary(&Asked{
			Kind:  "exclude",
			Input: []byte(fmt.Sprintf(`{"workspaceId":"%s","excludedPaths":["%s"]}`, folder, path)),
		}, r)
	}
	const three = "access commands history"
	for name, tc := range map[string]struct {
		ops  []Operation
		want string
	}{
		"replacement exclusions":      {[]Operation{exclude("one", "/a", lost), exclude("one", "/b", saved)}, ""},
		"another folder's exclusions": {[]Operation{exclude("one", "/a", lost), exclude("two", "/b", saved)}, "exclude"},
		"all three before dispatch":   {[]Operation{guide(all, "", "")}, three},
		"each kept on failed save":    {[]Operation{failed, ordinary(rename, held)}, three},
		"read only": {[]Operation{guide(&access.Request{
			WorkspaceID: "one",
			Access:      "read",
		}, "", "")}, "access"},
		"commands off": {[]Operation{guide(&access.Request{
			WorkspaceID: "one",
			Commands:    "none",
		}, "", "")}, "commands"},
		"history off": {[]Operation{guide(&access.Request{
			WorkspaceID:        "one",
			GitHistoryApproved: new(false),
		}, "", "")}, "history"},
		"workspace grant": {[]Operation{guide(&access.Request{
			WorkspaceID:      "one",
			Commands:         "workspace",
			PreviousCommands: "none",
		}, "", "")}, ""},
		"workspace may withdraw full": {[]Operation{guide(&access.Request{
			WorkspaceID:      "one",
			Commands:         "workspace",
			PreviousCommands: "full",
		}, "", "")}, "commands"},
		"never a grant": {[]Operation{guide(&access.Request{
			WorkspaceID:      "one",
			Commands:         "full",
			PreviousCommands: "none",
		}, "", ""), ordinary(write, lost)}, ""},
		"new choice in one scope": {[]Operation{failed, grant}, "commands history"},
		"history and commands across folders": {[]Operation{failed, guide(&access.Request{
			WorkspaceID:        "two",
			Commands:           "workspace",
			PreviousCommands:   "none",
			GitHistoryApproved: new(true),
		}, "done", "")}, "access history"},
		"another folder": {[]Operation{failed, guide(&access.Request{
			WorkspaceID: "two",
			Access:      "write",
		}, "done", "")}, three},
		"finished same folder": {[]Operation{failed, ordinary(write, saved)}, "commands history"},
		"workspace withdraws full": {[]Operation{ordinary(&Asked{
			Kind:  "commands",
			Input: []byte(`{"commands":"workspace"}`),
		}, lost), renamed}, "commands"},
		"full is never recovered": {[]Operation{ordinary(&Asked{
			Kind:  "commands",
			Input: []byte(`{"commands":"full"}`),
		}, lost), renamed}, ""},
		"verification still narrows": {[]Operation{ordinary(&Asked{
			Kind:  "commands",
			Input: []byte(`{"commands":"verification"}`),
		}, lost), renamed}, "commands"},
		"pending before other guide":    {[]Operation{pending, grant}, three},
		"pending before another change": {[]Operation{pending, renamed}, three},
		"late done":                     {[]Operation{guide(all, "done", "")}, ""},
		"late unknown":                  {[]Operation{guide(all, "unknown", "access")}, three},
		"answer then owner":             {[]Operation{guide(all, "unknown", "access"), renamed}, three},
		"not run": {[]Operation{{
			Guide: all,
			Receipt: &Receipt{
				Status: "refused",
				Unrun:  true,
			},
		}, ordinary(remove, &Receipt{
			Status: "refused",
			Unrun:  true,
		})}, ""},
		"unavailable": {[]Operation{{
			Guide: all,
			Receipt: &Receipt{
				Status: "refused",
				Code:   "SETTINGS_UNAVAILABLE",
			},
		}}, three},
		"invalid": {[]Operation{{
			Guide: all,
			Receipt: &Receipt{
				Status: "refused",
				Code:   "SETTINGS_INPUT_INVALID",
			},
		}}, ""},
		"lost":        {[]Operation{removed, ordinary(read, lost)}, "remove access"},
		"asked again": {[]Operation{removed, ordinary(read, lost), ordinary(read, held)}, "remove"},
		"keep": {[]Operation{failed, ordinary(&Asked{
			Kind:  "keep",
			Input: []byte("{}"),
		}, saved)}, ""},
		"confirmed refusal": {[]Operation{ordinary(remove, &Receipt{
			Status:   "refused",
			Withheld: new(false),
		})}, ""},
		"engine holds": {[]Operation{ordinary(remove, &Receipt{
			Status:   "refused",
			Withheld: new(true),
		}), ordinary(read, &Receipt{
			Status:   "unknown",
			Withheld: new(true),
		})}, "remove access"},
		"answered unknown": {[]Operation{ordinary(remove, &Receipt{
			Status:   "unknown",
			Withheld: new(false),
		})}, ""},
		"refused rename": {[]Operation{removed, ordinary(rename, &Receipt{Status: "refused"})}, "remove"},
		"saved addition": {[]Operation{removed, {Effect: add, Receipt: saved}}, "remove"},
		"verify and lost addition": {[]Operation{removed, {
			Effect:  verify,
			Receipt: saved,
		}, {
			Effect:  add,
			Receipt: lost,
		}}, "remove"},
		"lost choice or check": {[]Operation{{Effect: codex, Receipt: lost}}, "clearCodexRoute"},
		"failed probe": {[]Operation{removed, {
			Effect: codex,
			Receipt: &Receipt{
				Status:     "done",
				CodexError: "failure",
				Withheld:   new(false),
			},
		}}, "remove"},
		"found": {[]Operation{removed, {Effect: codex, Receipt: saved}}, "remove"},
		"chosen again": {[]Operation{{
			Effect:  codex,
			Receipt: lost,
		}, {
			Effect:  codex,
			Receipt: held,
		}}, ""},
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
			left, unknown := Outstanding(tc.ops, nil)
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
	first := Operation{
		ID:     "first",
		Engine: 1,
		Sent:   1,
		Effect: ordinary(&Asked{
			Kind:  "commands",
			Input: []byte(`{"commands":"none"}`),
		}, nil).Effect,
		Receipt: &Receipt{
			Status:   "unknown",
			Answered: 5,
		},
	}
	later := Operation{
		ID:     "next",
		Engine: 1,
		Sent:   2,
		Effect: ordinary(&Asked{
			Kind:  "keep",
			Input: []byte("{}"),
		}, nil).Effect,
		Receipt: &Receipt{
			Status:   "done",
			Answered: 3,
			Withheld: new(false),
		},
	}
	check := func(want int) {
		t.Helper()
		if left, unknown := Outstanding([]Operation{first, later}, nil); unknown || len(left) != want {
			t.Fatalf("left %v, unreadable %v", left, unknown)
		}
	}
	check(1)
	first.Effect = ordinary(&Asked{
		Kind:  "exclude",
		Input: []byte(`{"workspaceId":"one","excludedPaths":["/a"]}`),
	}, nil).Effect
	later.Effect = ordinary(&Asked{
		Kind:  "exclude",
		Input: []byte(`{"workspaceId":"one","excludedPaths":["/b"]}`),
	}, nil).Effect
	check(1)
	first.Effect = Effect{}
	later.Effect = ordinary(&Asked{
		Kind:  "keep",
		Input: []byte("{}"),
	}, nil).Effect
	first.Guide = &access.Request{
		OperationID: "first",
		WorkspaceID: "one",
		Access:      "read",
	}
	later.Engine = 2
	check(0)
	later.Engine = 1
	for _, state := range []string{"busy", "refused", "done", "failed"} {
		for _, step := range []string{"verify", "check", "start", ""} {
			if state == "failed" && step == "" {
				continue
			}
			first.Receipt = &Receipt{
				Answered: 5,
				Status:   "done",
				Guide: &access.Answer{
					OperationID: "first",
					State:       state,
					Step:        step,
				},
			}
			check(0)
		}
	}
}

func TestAnObservationMustNameTheSameOperation(t *testing.T) {
	op := Operation{
		ID:     "first",
		Engine: 1,
		Sent:   1,
		Guide: &access.Request{
			OperationID: "first",
			WorkspaceID: "folder",
			Access:      "read",
		},
		Receipt: &Receipt{
			Status:   "done",
			Answered: 2,
			Guide: &access.Answer{
				OperationID: "other",
				State:       "done",
			},
		},
	}
	if _, unknown := Outstanding([]Operation{op}, nil); !unknown {
		t.Fatal("a crossed observation settled the guide")
	}
	op.Receipt.Guide.OperationID = "first"
	if left, unknown := Outstanding([]Operation{op}, nil); unknown || len(left) != 0 {
		t.Fatal(left, unknown)
	}
}

func TestUnreadableEvidenceAndOverflow(t *testing.T) {
	op := Operation{
		ID:     "a",
		Engine: 1,
		Sent:   1,
		Effect: ordinary(&Asked{
			Kind:  "commands",
			Input: []byte(`{"commands":"none"}`),
		}, nil).Effect,
	}
	barrier := &Barrier{
		Engine: 1,
		Order:  1,
	}
	for _, bad := range []Operation{{}, {
		ID:     "b",
		Engine: 1,
		Sent:   2,
	}, {
		ID:     "b",
		Engine: 1,
		Sent:   2,
		Effect: Effect{Change: &authority.Change{
			Kind:  "remove",
			Input: []byte("{"),
		}},
	}, op} {
		if _, unknown := Outstanding([]Operation{op, bad}, nil); !unknown {
			t.Errorf("ignored %+v", bad)
		}
	}
	if _, unknown := Outstanding([]Operation{op}, barrier); !unknown {
		t.Error("overflow granted")
	}
	op.Engine, op.Sent = 2, 3
	op.Receipt = &Receipt{
		Answered: 4,
		Status:   "done",
		Withheld: new(false),
	}
	if _, unknown := Outstanding([]Operation{op}, barrier); !unknown {
		t.Error("an ordinary save cleared overflow")
	}
	op.Effect = ordinary(&Asked{
		Kind:  "keep",
		Input: []byte("{}"),
	}, nil).Effect
	op.Receipt.Withheld = new(true)
	if _, unknown := Outstanding([]Operation{op}, barrier); !unknown {
		t.Error("a keep that still withheld cleared overflow")
	}
	op.Receipt.Withheld = new(false)
	op.Engine = 1
	if _, unknown := Outstanding([]Operation{op}, barrier); !unknown {
		t.Error("same-engine keep cleared a pending withdrawal")
	}
	op.Engine = 2
	barrier.Order = 4
	if _, unknown := Outstanding([]Operation{op}, barrier); !unknown {
		t.Error("keep sent before compaction cleared the barrier")
	}
	barrier.Order = 2
	if _, unknown := Outstanding([]Operation{op}, barrier); unknown {
		t.Error("owner did not settle overflow")
	}
}

// A change without an answer comes as itself, and one that cannot be read, or is
// none that the authority applies, as a change nobody can name. A route change that
// an earlier engine left open reads no more, well formed as it is: what it was to
// give or take is unknown.
func TestWhatWasLeftOpenIsNamedWhereItCanBe(t *testing.T) {
	const id, at = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", "2026-12-23T00:00:00.000Z"
	commands := Asked{
		Kind:  "commands",
		Input: []byte(`{"commands":"none"}`),
	}
	changes, unknown := Left(nil, nil, []Asked{commands}, false)
	if unknown || len(changes) != 1 {
		t.Fatalf("a named change: %d, unknown %v", len(changes), unknown)
	}
	if next, err := changes[0](document.New().With("computer.commands", "verification")); err != nil || next.Text("computer.commands") != "none" {
		t.Fatal("not the change that was asked", err)
	}
	for _, odd := range []Asked{
		{
			Kind: "codexRoute",
			Input: []byte(`{"workspaceId":"` + id + `","transport":"codex-shared-proxy/v1","socketPath":"/s","expectedCodexHome":"/h","projectId":"` + id +
				`","projectRoot":"/p","projectIdentity":{"device":"1","inode":"2"},"gitCommonDirectory":"/p/.git","execution":{"sandbox":"read-only","approvalPolicy":"on-request"},` +
				`"harness":"codex","computerGeneration":1,"hostGeneration":1,"approvedAt":"` + at + `","expiresAt":1}`),
		},
		{Kind: "visitStep", Input: []byte(`{"step":"chatgpt"}`)},
		{Kind: "commands", Input: []byte(`{`)},
	} {
		if changes, unknown := Left(nil, nil, []Asked{commands, odd}, false); !unknown || len(changes) != 1 {
			t.Errorf("%s: %d, unknown %v", odd.Kind, len(changes), unknown)
		}
	}
	if changes, unknown := Left(nil, nil, nil, false); unknown || len(changes) != 0 {
		t.Error("something was left open", len(changes), unknown)
	}
}

// An engine that withheld a change nobody can name, or a window that could keep
// no more, leaves what is unknown.
func TestAWithheldChangeIsUnknown(t *testing.T) {
	for name, row := range map[string]struct {
		barrier  *Barrier
		withheld bool
		unknown  bool
	}{
		"nothing":   {nil, false, false},
		"withheld":  {nil, true, true},
		"a barrier": {&Barrier{}, false, true},
	} {
		if changes, unknown := Left(nil, row.barrier, nil, row.withheld); unknown != row.unknown || len(changes) != 0 {
			t.Error(name, len(changes), unknown)
		}
	}
}
