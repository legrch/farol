package request

import (
	"encoding/json"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// Operation records observations only. An answer can arrive after another send.
type Operation struct {
	ID                 string
	Command            string
	Engine, Sent       uint32
	Change             *Asked
	Add, Verify, Codex bool
	Guide              *access.Request
	Receipt            *Receipt
}

// Receipt includes the response fields relevant to admission and persistence.
type Receipt struct {
	Answered                 uint32
	Status, Code, CodexError string
	Unrun                    bool
	Withheld                 *bool
	Guide                    *access.Answer
}

type choice struct {
	ask      Asked
	folder   string
	withdraw bool
}

type decision struct {
	choices         []choice
	made, all, open bool
}

// Outstanding compares decisions in send order. A later decision can settle
// only what was already over when it began. Losing an engine ends its guides.
func Outstanding(operations []Operation, overflow bool) ([]Asked, bool) {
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
			if next.all {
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
		case "access", "history":
			return c.folder == old.folder
		default:
			return string(c.ask.Input) == string(old.ask.Input)
		}
	}
	return false
}

func (op Operation) matches() bool {
	raw, err := document.Decode([]byte(op.Command))
	command, ok := raw.(*document.Object)
	if err != nil || !ok {
		return false
	}
	kind := admission.Command(command.Text("kind"))
	switch {
	case op.Change != nil:
		return admission.Applies(kind, op.Change.Kind)
	case op.Codex:
		return kind == admission.SelectCodex || kind == admission.SelectOffered || kind == admission.VerifyCodex
	case op.Add:
		return kind == admission.AddFolder
	case op.Verify:
		return kind == admission.VerifyFolder
	}
	return false
}

func (op Operation) read() (decision, bool) {
	count := 0
	for _, present := range []bool{op.Change != nil, op.Add, op.Verify, op.Codex, op.Guide != nil} {
		if present {
			count++
		}
	}
	r := op.Receipt
	if count != 1 || r != nil && r.Status != "done" && r.Status != "unknown" && r.Status != "refused" {
		return decision{}, false
	}
	if op.Command != "" && !op.matches() {
		return decision{}, false
	}
	if op.Guide != nil {
		return op.guided()
	}
	if r != nil && (r.Guide != nil || r.Unrun && r.Status != "refused" || r.Status == "done" && r.Withheld == nil || r.CodexError != "" && !op.Codex) {
		return decision{}, false
	}
	if op.Verify || r != nil && (r.Unrun || r.Status == "refused" && r.Code == "SETTINGS_INPUT_INVALID" || op.Codex && r.CodexError != "") {
		return decision{}, true
	}
	d := decision{open: r == nil || r.Withheld == nil && r.Status == "unknown" || r.Withheld != nil && *r.Withheld}
	if r != nil && r.Status == "done" {
		d.made, d.all, d.open = true, !*r.Withheld, false
	}
	if op.Add {
		return d, true
	}
	a := Asked{Kind: "clearCodexRoute", Input: []byte("{}")}
	if op.Change != nil {
		a = *op.Change
	}
	input, err := a.input()
	if err != nil || !admission.Applied(a.Kind) {
		return decision{}, false
	}
	c := choice{ask: a, folder: input.Text("workspaceId"), withdraw: true}
	switch a.Kind {
	case "access":
		if len(input.Keys()) != 2 || c.folder == "" || !slices.Contains([]string{"read", "write"}, input.Text("access")) {
			return decision{}, false
		}
		c.withdraw = input.Text("access") == "read"
	case "history":
		approved, ok := input.Get("approved").(bool)
		if len(input.Keys()) != 2 || !ok || c.folder == "" {
			return decision{}, false
		}
		c.withdraw = !approved
	case "commands":
		c.withdraw = input.Text("commands") == "none"
	case "remove", "exclude":
		if c.folder == "" {
			return decision{}, false
		}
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
	// The plan can contain all three. Reduction selects only the first fallback.
	add := func(kind, folder string, input map[string]any, withdraw bool) {
		raw, err := json.Marshal(input)
		if err != nil {
			raw = nil
		}
		d.choices = append(d.choices, choice{Asked{Kind: kind, Input: raw}, folder, withdraw})
	}
	if q.Access != "" {
		add("access", q.WorkspaceID, map[string]any{"workspaceId": q.WorkspaceID, "access": q.Access}, q.Access == "read")
	}
	if q.Commands != "" {
		add("commands", "", map[string]any{"commands": q.Commands}, q.Commands == "none")
	}
	if q.GitHistoryApproved != nil {
		add("history", q.WorkspaceID, map[string]any{"workspaceId": q.WorkspaceID, "approved": *q.GitHistoryApproved}, !*q.GitHistoryApproved)
	}
	return d, true
}
