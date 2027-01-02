// Package access decides the next effect of one owner-approved folder change.
// The caller runs it through the ordinary settings and connector owners.
package access

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Request binds the choices to the Computer and connector the owner saw.
type Request struct {
	// Only the engine knows whether the folder is that of the last addition.
	NewlyAdded          bool
	Continues           string
	PreviousRuntime     string
	PreviousCommands    string
	OperationID         string
	WorkspaceID         string
	Access              string
	Commands            string
	FilePolicy          string
	GitHistoryApproved  *bool
	BuildID             string
	TunnelID            string
	Credential          string
	ExecutableSHA256    string
	SelectedApp         string
	CommandGeneration   *uint64
	Generation          uint64
	ConnectorGeneration uint64
	FolderIDs           []string
}

// Step is one effect. The caller supplies a fresh CheckID for verify and check.
type Step struct {
	Kind              string
	WorkspaceID       string
	Value             string
	CheckID           string
	Generation        *uint64
	Revision          *uint64
	CommandGeneration *uint64
	// Binding is supplied only by the verification that first bound the folder.
	Binding *folder.Binding
}

// CommitsFull marks the write of Full. Its result alone settles the choice.
func (s Step) CommitsFull() bool {
	return s.Kind == "commands" && s.Value == "full"
}

// Plan advances only after the caller acknowledges the effect and supplies its
// saved result. A settings revision alone says nothing about a folder grant.
type Plan struct {
	request  Request
	saved    *document.Object
	steps    []Step
	previous string
	ready    bool
	owed     bool
}

// Reductions lists each withdrawal that can still run over stale consent.
func Reductions(req Request, saved *document.Object) []Step {
	var steps []Step
	if req.Access == "read" {
		steps = append(steps, Step{
			Kind:        "access",
			WorkspaceID: req.WorkspaceID,
			Value:       "read",
		})
	}
	if admission.WithdrawsCommands(req.Commands, req.PreviousCommands) && admission.WithdrawsCommands(req.Commands, saved.Text("computer.commands")) {
		steps = append(steps, Step{
			Kind:  "commands",
			Value: req.Commands,
		})
	}
	if req.GitHistoryApproved != nil && !*req.GitHistoryApproved {
		steps = append(steps, Step{
			Kind:        "git",
			WorkspaceID: req.WorkspaceID,
			Value:       "false",
		})
	}
	return steps
}

const mcp = "connectors.secureMcp"

// Live includes a saved unreachable process. It too must be stopped before a change.
func Live(d *document.Object) bool {
	return d.At(mcp+".runtime") != nil
}

func (r Request) connected(d *document.Object) bool {
	c := d.At(mcp)
	app := c.At("chatgptApp")
	chosen := ""
	if app != nil && app.Text("tunnelId") == c.Text("tunnelId") && app.Count("connectorGeneration") == c.Count("generation") {
		chosen = app.Text("name")
	}
	return r.ConnectorGeneration == c.Count("generation") && r.TunnelID == c.Text("tunnelId") &&
		r.Credential == c.Text("credential") && r.ExecutableSHA256 == c.Text("tunnelClient.executableSha256") &&
		r.SelectedApp == chosen
}

func folders(d *document.Object) []*document.Object {
	list := d.List("computer.workspaces")
	out := make([]*document.Object, len(list))
	for i, member := range list {
		out[i], _ = member.(*document.Object)
	}
	return out
}

func settingsFolder(d *document.Object, id string) *document.Object {
	for _, w := range folders(d) {
		if w.Text("workspaceId") == id {
			return w
		}
	}
	return nil
}

// Valid checks the choices before looking at a saved document.
func (req Request) Valid() bool {
	if req.Commands != "" && req.Commands != "none" && !authority.Commands(req.PreviousCommands).Valid() {
		return false
	}
	if req.Commands == "full" && (req.Access != "" || req.FilePolicy != "" || req.GitHistoryApproved != nil || req.Continues != "") {
		return false
	}
	return (req.Continues == "" || req.Continues == "addition" || req.Continues == "removal") &&
		(req.PreviousRuntime == "" || req.Continues != "") && req.WorkspaceID != "" &&
		(req.Access == "" || folder.ValidAccess(authority.Access(req.Access))) &&
		(req.Commands == "" || authority.Commands(req.Commands).Valid()) &&
		(req.FilePolicy == "" || req.FilePolicy == string(authority.RootScopedFiles))
}

// An old command grant without its displayed consent cannot be resumed.
// Recovery can still read its withdrawal evidence through Valid.
func (req Request) grantsCommands() bool {
	return req.Commands != "" && !admission.WithdrawsCommands(req.Commands, req.PreviousCommands)
}

// New compares consent before even asking for a pause. The listed IDs are a
// set at admission. Once admitted, the saved order and roots bind every step.
func New(req Request, buildID string, d *document.Object, owed bool) (*Plan, string) {
	if !req.Valid() || req.grantsCommands() && req.CommandGeneration == nil {
		return nil, "refused"
	}
	if d == nil {
		return nil, "unknown"
	}
	target := settingsFolder(d, req.WorkspaceID)
	ids := []string{}
	list := folders(d)
	for _, w := range list {
		ids = append(ids, w.Text("workspaceId"))
	}
	slices.Sort(ids)
	consent := slices.Clone(req.FolderIDs)
	slices.Sort(consent)
	if req.grantsCommands() && *req.CommandGeneration != d.Count("computer.commandGeneration") {
		return nil, "changed"
	}
	if req.Commands != "" && req.Commands != "none" && req.PreviousCommands != d.Text("computer.commands") {
		return nil, "changed"
	}
	if target == nil || buildID == "" || req.BuildID != buildID || req.Generation != d.Count("computer.generation") ||
		!req.connected(d) || !slices.Equal(ids, consent) || len(slices.Compact(ids)) != len(ids) {
		return nil, "changed"
	}
	if uncertain(d) {
		return nil, "unknown"
	}
	if req.Commands == "" && commandsReady(d, list, req) {
		req.Commands = "workspace"
	}
	if req.GitHistoryApproved == nil && req.Commands == "workspace" {
		req.GitHistoryApproved = new(true)
	}
	if req.CommandGeneration != nil {
		req.CommandGeneration = new(*req.CommandGeneration)
	}
	// A change that found no connection takes over none that an earlier one
	// ended. Full continues no change, so the owner's choice of it takes it over.
	p := &Plan{
		request:  req,
		saved:    d,
		owed:     (req.Commands == "full" || req.PreviousRuntime != "") && owed,
		previous: d.Text(mcp + ".runtime.runtimeGeneration"),
		ready:    d.Text(mcp+".runtime.state") == "ready",
	}
	p.prepare(d, target)
	return p, ""
}

// Owe takes up a permission to resume that the plan's own stop gained. Only
// Full does: its write withdraws the checks of a runtime that was not ready too.
func (p *Plan) Owe() {
	p.owed = p.owed || p.request.Commands == "full"
}

// FolderSet describes the current publication candidates. Add checks the
// length of the entire saved list, including folders without an identity.
type FolderSet struct {
	Identified     uint32
	Exclusions     uint32
	FolderLimit    uint32
	ExclusionLimit uint32
	AddLimit       uint32
	CommandsReady  bool
	CommandChoices []string
	ShellRefusal   string
}

// Describe includes every saved folder in command consent. Only an
// addition can inherit consent from the set before the change.
func Describe(d *document.Object) FolderSet {
	list := folders(d)
	set := FolderSet{
		FolderLimit:    authority.ApprovedWorkspaces,
		ExclusionLimit: authority.ApprovedExclusions,
		AddLimit:       authority.ApprovedWorkspaces,
		CommandsReady:  commandsReady(d, list, Request{}),
		CommandChoices: []string{string(authority.NoCommands)},
	}
	// A grant needs a current guide target. Withdrawal also works without one.
	if len(list) != 0 && !uncertain(d) {
		set.CommandChoices = append(set.CommandChoices, string(authority.WorkspaceCommands), string(authority.FullCommands))
	}
	for _, w := range list {
		if w.At("rootIdentity") != nil {
			set.Identified++
			set.Exclusions += uint32(len(w.List("excludedPaths")))
		}
	}
	return set
}

func commandsReady(d *document.Object, list []*document.Object, req Request) bool {
	if !approval.RestrictedShell(authority.Commands(d.Text("computer.commands")), authority.FilePolicy(d.Text("computer.filePolicy"))) {
		return false
	}
	for _, w := range list {
		// Adding a folder starts it without Git. Inherit only what was
		// ready for every folder before this addition.
		if req.NewlyAdded && w.Text("workspaceId") == req.WorkspaceID {
			continue
		}
		if !w.Flag("gitHistoryApproved") {
			return false
		}
	}
	return true
}

func (p *Plan) prepare(d, target *document.Object) {
	req := p.request
	if Live(d) {
		p.steps = append(p.steps, Step{Kind: "stop"})
	}
	if req.Commands == "full" {
		p.steps = append(p.steps, Step{
			Kind:              "commands",
			Value:             req.Commands,
			CommandGeneration: req.CommandGeneration,
		})
		// Full approves no Git history. Only the check it withdraws comes back.
		if id := identified(d, target); id != "" {
			p.steps = append(p.steps, Step{
				Kind:        "verify",
				WorkspaceID: id,
			})
		}
		return
	}
	accessChanged := req.Access != "" && req.Access != target.Text("access")
	commandsChanged := req.Commands != "" && req.Commands != d.Text("computer.commands")
	// Access and Commands also clear Git history. An explicit withdrawal
	// must otherwise precede any widening step.
	readOnly := accessChanged && req.Access == "read"
	reduceCommands := commandsChanged && admission.WithdrawsCommands(req.Commands, d.Text("computer.commands"))
	if readOnly {
		p.steps = append(p.steps, Step{
			Kind:        "access",
			WorkspaceID: req.WorkspaceID,
			Value:       "read",
		})
	}
	if reduceCommands || req.Commands == "none" {
		p.steps = append(p.steps, Step{
			Kind:  "commands",
			Value: req.Commands,
		})
	}
	git := req.GitHistoryApproved
	if git != nil && !*git && target.Flag("gitHistoryApproved") && !readOnly && !reduceCommands {
		p.steps = append(p.steps, Step{
			Kind:        "git",
			WorkspaceID: req.WorkspaceID,
			Value:       "false",
		})
	}
	if accessChanged && !readOnly {
		p.steps = append(p.steps, Step{
			Kind:        "access",
			WorkspaceID: req.WorkspaceID,
			Value:       req.Access,
		})
	}
	if req.FilePolicy != "" && req.FilePolicy != d.Text("computer.filePolicy") {
		p.steps = append(p.steps, Step{
			Kind:  "policy",
			Value: req.FilePolicy,
		})
	}
	if commandsChanged && !reduceCommands {
		p.steps = append(p.steps, Step{
			Kind:              "commands",
			Value:             req.Commands,
			CommandGeneration: req.CommandGeneration,
		})
	}

	approved := target.Flag("gitHistoryApproved") && !accessChanged && !commandsChanged
	p.steps = append(p.steps, Step{
		Kind:        "verify",
		WorkspaceID: req.WorkspaceID,
	})
	if git != nil && *git && !approved {
		p.steps = append(p.steps, Step{
			Kind:        "git",
			WorkspaceID: req.WorkspaceID,
			Value:       "true",
		}, Step{
			Kind:        "verify",
			WorkspaceID: req.WorkspaceID,
		})
	}
	if git != nil && *git && req.Commands == "workspace" {
		secondary := false
		for _, w := range folders(d) {
			id := w.Text("workspaceId")
			if id != req.WorkspaceID && (commandsChanged || !w.Flag("gitHistoryApproved")) {
				p.steps = append(p.steps, Step{
					Kind:        "verify",
					WorkspaceID: id,
				}, Step{
					Kind:        "git",
					WorkspaceID: id,
					Value:       "true",
				})
				secondary = true
			}
		}
		// Each Git grant clears Computer verification. Restore it once
		// after the last grant so the remaining checks can grant Shell.
		if secondary {
			p.steps = append(p.steps, Step{
				Kind:        "verify",
				WorkspaceID: req.WorkspaceID,
			})
		}
	}
}

// identified prefers the target. Verifying a folder without an identity would
// bind it, which the choice of Full access never asked for.
func identified(d, target *document.Object) string {
	for _, w := range append([]*document.Object{target}, folders(d)...) {
		if w.At("rootIdentity") != nil {
			return w.Text("workspaceId")
		}
	}
	return ""
}

func uncertain(d *document.Object) bool {
	return d.Flag("setup.connect.outcomeUnknown") || settings.Unsettled(d)
}

func (p *Plan) current(d *document.Object) string {
	if d == nil {
		return "unknown"
	}
	if !p.request.connected(d) || !document.Same(d.At("computer").Without("name"), p.saved.At("computer").Without("name")) ||
		!document.Same(d.At(mcp+".runtime"), p.saved.At(mcp+".runtime")) {
		return "changed"
	}
	if uncertain(d) {
		return "unknown"
	}
	return ""
}

// Next consults the current evidence after all grant changes. A generation
// raised by one check may carry other checks forward.
func (p *Plan) Next(d *document.Object) (Step, string) {
	if state := p.current(d); state != "" {
		return Step{}, state
	}
	if len(p.steps) > 0 {
		return p.steps[0].bound(d), ""
	}
	state, err := settings.Read(d)
	if err != nil {
		return Step{}, "unknown"
	}
	for _, w := range state.Computer.Workspaces {
		unbound := p.request.Commands == "full" && w.RootIdentity == nil
		if !unbound && !checked(d, state, w, p.request.BuildID) {
			return Step{
				Kind:        "check",
				WorkspaceID: w.WorkspaceID,
			}.bound(d), ""
		}
	}
	if p.ready || p.owed && configured(d) {
		return Step{Kind: "start"}, ""
	}
	return Step{}, "done"
}

// Only withdrawals can safely cross a change in scope.
func (s Step) bound(d *document.Object) Step {
	if s.CommitsFull() {
		// Bind the entire scope just checked, including the connector after any stop.
		s.Revision = new(d.Count("revision"))
	}
	switch {
	case s.Kind == "stop", s.Kind == "access" && s.Value == "read",
		s.Kind == "commands" && admission.WithdrawsCommands(s.Value, d.Text("computer.commands")),
		s.Kind == "git" && s.Value == "false":
	default:
		s.Generation = new(d.Count("computer.generation"))
	}
	return s
}

func configured(d *document.Object) bool {
	saved, err := settings.Restorable(d)
	return err == nil && !saved.TaskRoute && saved.Settings.Connector.Configured()
}
