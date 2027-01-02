package settings

import (
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// Change is one change of the owner's document. It answers the document it
// would be, and the same one when it changes nothing.
type Change func(before *document.Object) (*document.Object, error)

// absent are the members the file leaves out instead of writing null.
var absent = map[string]bool{
	"gitMetadata": true,
	"chatgptApp":  true,
}

// saved reads what the Computer rules see of a document.
func saved(d *document.Object) (snapshot.Computer, snapshot.Readiness, error) {
	var computer snapshot.Computer
	var step snapshot.Readiness
	if err := json.Unmarshal(document.Compact(d.At("computer")), &computer); err != nil {
		return computer, step, err
	}
	return computer, step, json.Unmarshal(document.Compact(d.At("setup.computer")), &step)
}

// record reads what the connector rules see of a document.
func record(d *document.Object) (connector.Settings, error) {
	var out savedSettings
	facts := document.New(
		document.Pair{
			Key:   "revision",
			Value: d.Get("revision"),
		},
		document.Pair{
			Key: "computer",
			Value: document.New(
				document.Pair{
					Key:   "generation",
					Value: d.Get("computer.generation"),
				},
				document.Pair{
					Key:   "workspaces",
					Value: d.Get("computer.workspaces"),
				},
				document.Pair{
					Key:   "verified",
					Value: d.Get("setup.computer.verified"),
				},
			),
		},
		document.Pair{
			Key:   "connector",
			Value: d.Get("connectors.secureMcp"),
		},
		document.Pair{
			Key:   "connect",
			Value: d.Get("setup.connect"),
		},
	)
	err := json.Unmarshal(document.Compact(facts), &out)
	return out.value(), err
}

// As reads one object of a parsed input as the value of the same member names.
func As[T any](object *document.Object) (value T, err error) {
	if object == nil {
		return value, domain.ErrSettingsNothing
	}
	return value, json.Unmarshal(document.Compact(object), &value)
}

// Superseding gives the next revision to a change that changes nothing.
func Superseding(change Change) Change {
	return func(before *document.Object) (*document.Object, error) {
		next, err := change(before)
		if err == nil && next == before {
			next = before.With("revision", before.Count("revision")+1)
		}
		return next, err
	}
}

// Leaves reports a change that answers d as it is.
func Leaves(d *document.Object, change Change) bool {
	next, err := change(d)
	return err == nil && next == d
}

// Inherited classifies one change of the engine before this one over the saved
// document: candidate is what it makes of it, takes says that it takes something
// away, and unknown that nobody can say.
func Inherited(before *document.Object, change Change) (candidate *document.Object, takes, unknown bool) {
	candidate, err := change(before)
	switch {
	case errors.Is(err, domain.ErrFolderMissing):
		// The folder is not in the document: there is nothing to take from it.
	case errors.Is(err, domain.ErrHostIncompatible):
		// The rule refuses it over this document, so the saved Codex stays chosen.
	case errors.Is(err, domain.ErrAuthorityMoved):
		// The saved choice already excludes the requested grant.
	case err != nil:
		return candidate, false, true
	case TakesAway(before, candidate):
		return candidate, true, false
	}
	return candidate, false, false
}

// Held is the connector record of a document with the Computer facts it is
// judged against.
func Held(d *document.Object) (connector.Settings, error) {
	return record(d)
}

// Recorded is the change one connector rule makes of the document.
func Recorded(rule func(connector.Settings) (connector.Delta, error)) Change {
	return func(before *document.Object) (*document.Object, error) {
		held, err := record(before)
		if err != nil {
			return nil, err
		}
		delta, err := rule(held)
		if err != nil {
			return nil, err
		}
		return recorded(before, delta)
	}
}

// Shown is what a document in hand says, false where there is none or it cannot
// be read.
func Shown(d *document.Object) (State, bool) {
	if d == nil {
		return State{}, false
	}
	state, err := Read(d)
	return state, err == nil
}

// Read is what the Computer rules see of a document.
func Read(d *document.Object) (State, error) {
	computer, step, err := saved(d)
	if err != nil {
		return State{}, err
	}
	return State{
		Revision: d.Count("revision"),
		Computer: computer,
		Step:     step,
	}, nil
}

// Ruled is the change one Computer rule makes of the document.
func Ruled(rule func(State) (Delta, error)) Change {
	return func(before *document.Object) (*document.Object, error) {
		state, err := Read(before)
		if err != nil {
			return nil, err
		}
		delta, err := rule(state)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(Spell(delta))
		if err != nil {
			return nil, err
		}
		value, err := document.Decode(raw)
		if err != nil {
			return nil, err
		}
		patch, _ := value.(*document.Object)
		return Patched(before, patch)
	}
}

// Withdrawal is the change that withdraws folders found gone, judged against the
// connector record of the document it changes.
func Withdrawal(observations []Observation) Change {
	return func(before *document.Object) (*document.Object, error) {
		held, err := record(before)
		if err != nil {
			return nil, err
		}
		saved := ConnectorRuntime{ConnectUnknown: held.Connect.OutcomeUnknown}
		if runtime := held.Connector.Runtime; runtime != nil {
			saved.Runtime = Runtime(runtime.State)
		}
		return Ruled(func(state State) (Delta, error) { return Withdraw(state, observations, saved) })(before)
	}
}

// Facts is one revision as the Computer and connector rules are given it: the
// names the file stores, without what has an owner of its own.
func Facts(d *document.Object) *document.Object {
	computer := d.At("computer").Without("pendingEdit").Without("commandGeneration")
	workspaces := []any{}
	for _, member := range computer.List("workspaces") {
		workspace, _ := member.(*document.Object)
		workspaces = append(workspaces, workspace.Without("continuity"))
	}
	return document.New(
		document.Pair{
			Key:   "revision",
			Value: d.Get("revision"),
		},
		document.Pair{
			Key:   "computer",
			Value: computer.With("workspaces", workspaces),
		},
		document.Pair{
			Key:   "step",
			Value: d.Get("setup.computer"),
		},
		document.Pair{
			Key:   "connector",
			Value: d.Get("connectors.secureMcp"),
		},
		document.Pair{
			Key:   "connect",
			Value: d.Get("setup.connect"),
		},
	)
}

// assign writes the changed members of one section.
func assign(into, changes *document.Object) *document.Object {
	for _, name := range changes.Keys() {
		value, _ := changes.Member(name)
		if value == nil && absent[name] {
			into = into.Without(name)
		} else {
			into = into.With(name, value)
		}
	}
	return into
}

// Patched is the document with the answer of a rule in it, or the same document
// when the answer changes nothing. It refuses an answer for another revision or
// for a folder the document does not hold.
func Patched(d, patch *document.Object) (*document.Object, error) {
	if revision, ok := patch.Member("revision"); ok && revision != d.Get("revision") && patch.Count("revision") != d.Count("revision")+1 {
		return nil, domain.ErrSettingsInput
	}
	held := func(id string) bool {
		_, at := FolderAt(d.List("computer.workspaces"), id)
		return at >= 0
	}
	removed, removes := patch.Member("removed")
	if removes && !held(patch.Text("removed")) {
		return nil, domain.ErrFolderMissing
	}
	for _, member := range patch.List("folders") {
		if change, _ := member.(*document.Object); !held(change.Text("workspaceId")) {
			return nil, domain.ErrFolderMissing
		}
	}
	if len(patch.Keys()) == 0 {
		return d, nil
	}
	next := d
	if revision, ok := patch.Member("revision"); ok {
		next = next.With("revision", revision)
	}
	for _, name := range []string{"generation", "name", "commands", "filePolicy"} {
		if value, ok := patch.Member(name); ok {
			next = next.With("computer."+name, value)
		}
	}
	workspaces := []any{}
	for _, member := range next.List("computer.workspaces") {
		workspace, _ := member.(*document.Object)
		if !removes || workspace.Text("workspaceId") != removed {
			workspaces = append(workspaces, workspace)
		}
	}
	if added := patch.At("added"); added != nil {
		// A folder that was never checked has no check at all.
		if added.Get("accessCheck") == nil {
			added = added.Without("accessCheck")
		}
		workspaces = append(workspaces, added)
	}
	for _, member := range patch.List("folders") {
		change, _ := member.(*document.Object)
		workspace, at := FolderAt(workspaces, change.Text("workspaceId"))
		if at < 0 {
			return nil, domain.ErrFolderMissing
		}
		workspace = assign(workspace, change.Without("workspaceId"))
		// A folder that gains its identity saves its missing check as absent.
		if _, ok := change.Member("rootIdentity"); ok && workspace.Get("accessCheck") == nil {
			workspace = workspace.With("accessCheck", nil)
		}
		workspaces[at] = workspace
	}
	next = next.With("computer.workspaces", workspaces)
	next = next.With("setup.computer", assign(next.At("setup.computer"), patch.At("step")))
	next = next.With("connectors.secureMcp", assign(next.At("connectors.secureMcp"), patch.At("connector")))
	if patch.Flag("dropRuntime") {
		next = next.With("connectors.secureMcp.runtime", nil)
	}
	if connect := patch.At("connect"); connect != nil {
		next = next.With("setup.connect", connect)
	}
	return narrowClaude(next, patch)
}

// FolderAt finds a saved folder and its place, or -1.
func FolderAt(workspaces []any, id string) (*document.Object, int) {
	for at, member := range workspaces {
		if workspace, _ := member.(*document.Object); workspace.Text("workspaceId") == id {
			return workspace, at
		}
	}
	return nil, -1
}

// recorded writes the answer of a connector rule into the document, or returns
// the same document when nothing changes.
func recorded(d *document.Object, delta connector.Delta) (*document.Object, error) {
	if delta.Unchanged() {
		return d, nil
	}
	raw, err := json.Marshal(SpellRecord(delta))
	if err != nil {
		return nil, err
	}
	value, err := document.Decode(raw)
	if err != nil {
		return nil, err
	}
	patch, _ := value.(*document.Object)
	return Patched(d, patch)
}
