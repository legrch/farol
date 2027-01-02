package request

import (
	"encoding/json"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/reduction"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Operation records observations only. An answer can arrive after another send.
type Operation struct {
	ID string
	Effect
	Engine  uint32
	Sent    uint32
	Guide   *access.Request
	Receipt *Receipt
}

// Receipt includes the response fields relevant to admission and persistence.
type Receipt struct {
	Answered   uint32
	Status     string
	Code       string
	CodexError string
	Unrun      bool
	Withheld   *bool
	Guide      *access.Answer
}

type choice struct {
	ask      Asked
	folder   string
	withdraw bool
}

type decision struct {
	choices []choice
	made    bool
	all     bool
	open    bool
}

// Barrier bounds unresolved operations the window could no longer carry.
// Only the loss of their engine proves that all of them have ended.
type Barrier struct {
	Engine uint32
	Order  uint32
}

// Outstanding compares decisions in send order. A later decision can settle
// only what was already over when it began. Losing an engine ends its guides.
func Outstanding(operations []Operation, barrier *Barrier) ([]Asked, bool) {
	overflow := barrier != nil
	if len(operations) > 32 {
		return nil, true
	}
	var open []decision
	seen := map[string]bool{}
	var last uint32
	for i, op := range operations {
		if op.ID == "" || seen[op.ID] || op.Engine == 0 || op.Sent <= last {
			return nil, true
		}
		if i > 0 && op.Engine < operations[i-1].Engine || op.Receipt != nil && op.Receipt.Answered <= op.Sent {
			return nil, true
		}
		seen[op.ID], last = true, op.Sent
		next, ok := op.read()
		if !ok {
			return nil, true
		}
		if next.made {
			if next.all && overflow && barrier.endedBefore(op) {
				overflow = false
			}
			for j, earlier := range operations[:i] {
				if !earlier.endedBefore(op) {
					continue
				}
				open[j].choices = slices.DeleteFunc(open[j].choices, next.replaces)
			}
		}
		open = append(open, next)
	}
	var left []Asked
	for _, d := range open {
		for _, c := range d.choices {
			if d.open && c.withdraw {
				left = append(left, c.ask)
			}
		}
	}
	return left, overflow
}

// Left is what the engine before this one left open: the changes that can be
// named, and whether there is one that nobody can name. withheld says that it
// withheld such a change, and unanswered are the ones it gave no answer to. A
// change that cannot be read counts as one that nobody can name.
func Left(operations []Operation, barrier *Barrier, unanswered []Asked, withheld bool) (changes []settings.Change, unknown bool) {
	if barrier == nil && withheld {
		// An unreadable log has no provable end.
		barrier = &Barrier{}
	}
	remaining, unknown := Outstanding(operations, barrier)
	remaining = append(remaining, unanswered...)
	for _, open := range remaining {
		change, err := open.Decided()
		if err != nil || !admission.Applied(open.Kind) {
			unknown = true
			continue
		}
		if open.Kind == "commands" {
			change = reduction.ReduceCommands(change)
		}
		changes = append(changes, change)
	}
	return changes, unknown
}

func (b Barrier) endedBefore(next Operation) bool {
	return b.Engine != 0 && b.Order != 0 && b.Engine < next.Engine && b.Order < next.Sent
}

func (op Operation) endedBefore(next Operation) bool {
	if op.Engine != next.Engine {
		return true
	}
	r := op.Receipt
	if r == nil || r.Answered >= next.Sent {
		return false
	}
	return op.Guide == nil || r.Unrun || r.Code == "SETTINGS_INPUT_INVALID" && r.Status == "refused" ||
		r.Guide != nil && r.Guide.State != "running"
}

func (d decision) replaces(old choice) bool {
	if d.all {
		return true
	}
	for _, c := range d.choices {
		if c.ask.Kind != old.ask.Kind {
			continue
		}
		switch c.ask.Kind {
		case "commands":
			return true
		case "access", "history", "remove", "exclude":
			return c.folder == old.folder
		default:
			return string(c.ask.Input) == string(old.ask.Input)
		}
	}
	return false
}

func (op Operation) read() (decision, bool) {
	r := op.Receipt
	if r != nil && r.Status != "done" && r.Status != "unknown" && r.Status != "refused" {
		return decision{}, false
	}
	if op.Guide != nil {
		if op.Effect != (Effect{}) {
			return decision{}, false
		}
		return op.guided()
	}
	if _, ok := op.Validate(); !ok {
		return decision{}, false
	}
	if r != nil && (r.Guide != nil || r.Unrun && r.Status != "refused" || r.Status == "done" && r.Withheld == nil || r.CodexError != "" && op.Codex == nil) {
		return decision{}, false
	}
	if op.Verify != nil || r != nil && (r.Unrun || r.Status == "refused" && r.Code == "SETTINGS_INPUT_INVALID" || op.Codex != nil && r.CodexError != "") {
		return decision{}, true
	}
	d := decision{open: r == nil || r.Withheld == nil && r.Status == "unknown" || r.Withheld != nil && *r.Withheld}
	if r != nil && r.Status == "done" {
		d.made, d.open = true, false
		d.all = op.Change != nil && op.Change.Kind == "keep" && !*r.Withheld
	}
	if op.Add != nil {
		return d, true
	}
	a := Asked{
		Kind:  "clearCodexRoute",
		Input: []byte("{}"),
	}
	if op.Change != nil {
		a = Asked{
			Kind:     op.Change.Kind,
			Now:      op.Change.Now,
			Revision: op.Change.Revision,
			Input:    op.Change.Input,
		}
	}
	input, err := a.input()
	if err != nil || !admission.Applied(a.Kind) {
		return decision{}, false
	}
	c := choice{
		ask:      a,
		folder:   input.Text("workspaceId"),
		withdraw: true,
	}
	switch a.Kind {
	case "access":
		if len(input.Keys()) != 2 {
			return decision{}, false
		}
		c.withdraw = input.Text("access") == "read"
	case "history":
		if len(input.Keys()) != 2 {
			return decision{}, false
		}
		c.withdraw = !input.Flag("approved")
	case "commands":
		c.withdraw = authority.Commands(input.Text("commands")) != authority.FullCommands
	case "rename":
		if input.Text("name") == "" {
			return decision{}, false
		}
		c.withdraw = false
	case "keep":
		if len(input.Keys()) != 0 {
			return decision{}, false
		}
		c.withdraw = false
	}
	d.choices = []choice{c}
	return d, true
}

func (op Operation) guided() (decision, bool) {
	q := op.Guide
	if !q.Valid() || q.OperationID != op.ID {
		return decision{}, false
	}
	d := decision{open: true}
	if r := op.Receipt; r != nil {
		if r.Status == "done" && r.Guide == nil || r.Guide != nil && (r.Unrun || r.Status != "done") || r.Withheld != nil || r.CodexError != "" {
			return decision{}, false
		}
		if a := r.Guide; a != nil {
			if a.OperationID != op.ID || !slices.Contains([]string{"running", "done", "busy", "changed", "unknown", "failed", "refused"}, a.State) {
				return decision{}, false
			}
			d.made = a.State == "done"
			d.open = !(d.made || a.State == "busy" || a.State == "refused" && a.Step == "" ||
				a.Step == "verify" || a.Step == "check" || a.Step == "start")
		} else {
			d.open = !r.Unrun && !(r.Status == "refused" && r.Code == "SETTINGS_INPUT_INVALID")
		}
	}
	// Recover each requested withdrawal independently.
	add := func(kind, folder string, input map[string]any, withdraw bool) {
		raw, err := json.Marshal(input)
		if err != nil {
			raw = nil
		}
		d.choices = append(d.choices, choice{Asked{
			Kind:  kind,
			Input: raw,
		}, folder, withdraw})
	}
	if q.Access != "" {
		add("access", q.WorkspaceID, map[string]any{
			"workspaceId": q.WorkspaceID,
			"access":      q.Access,
		}, q.Access == "read")
	}
	if q.Commands != "" {
		add("commands", "", map[string]any{"commands": q.Commands}, admission.WithdrawsCommands(q.Commands, q.PreviousCommands))
	}
	if q.GitHistoryApproved != nil {
		add("history", q.WorkspaceID, map[string]any{
			"workspaceId": q.WorkspaceID,
			"approved":    *q.GitHistoryApproved,
		}, !*q.GitHistoryApproved)
	}
	return d, true
}
