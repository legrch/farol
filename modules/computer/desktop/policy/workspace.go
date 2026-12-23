package policy

import (
	"encoding/json"

	"github.com/legrch/farol/modules/computer/domain/authority"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/mutation"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

type choice func(facts, json.RawMessage) (settings.Delta, error)

// over decodes the input of one settings rule.
func over[T any](rule func(facts, T) (settings.Delta, error)) choice {
	return func(read facts, raw json.RawMessage) (settings.Delta, error) {
		var input T
		if strict(raw, &input) != nil {
			return settings.Delta{}, errInput
		}
		return rule(read, input)
	}
}

// selected names the folder a rule is about.
type selected struct {
	WorkspaceID string `json:"workspaceId"`
}

// binding is one file operation as it was admitted.
type binding struct {
	OperationID        string `json:"operationId"`
	WorkspaceID        string `json:"workspaceId"`
	RelativePath       string `json:"relativePath"`
	BeforeSHA256       string `json:"beforeSha256"`
	ComputerGeneration uint64 `json:"computerGeneration"`
}

type observed struct {
	WorkspaceID  string   `json:"workspaceId"`
	Root         string   `json:"root"`
	RootIdentity identity `json:"rootIdentity"`
	Evidence     struct {
		AccessCheck *check                  `json:"accessCheck"`
		Verified    *connector.Verification `json:"verified"`
	} `json:"evidence"`
}

type verified struct {
	WorkspaceID        string   `json:"workspaceId"`
	Profile            string   `json:"profile"`
	RuntimeGeneration  string   `json:"runtimeGeneration"`
	BuildID            string   `json:"buildId"`
	Protocol           string   `json:"protocol"`
	CheckID            string   `json:"checkId"`
	CheckedAt          string   `json:"checkedAt"`
	VerifiedAt         string   `json:"verifiedAt"`
	RootIdentity       identity `json:"rootIdentity"`
	WritableByOthers   bool     `json:"writableByOthers"`
	ExpectedGeneration *uint64  `json:"expectedGeneration"`
	ExpectedRoot       *string  `json:"expectedRoot"`
	// Absent: not measured. Null: the metadata is inside the root.
	GitMetadata json.RawMessage `json:"gitMetadata"`
}

// choices are the settings rules by the name a command gives them.
var choices = map[string]choice{
	"add": over(func(f facts, in struct {
		ID           string           `json:"id"`
		Home         string           `json:"home"`
		Root         string           `json:"root"`
		Label        string           `json:"label"`
		Access       authority.Access `json:"access"`
		RootIdentity *identity        `json:"rootIdentity"`
	}) (settings.Delta, error) {
		cmd := settings.AddCommand{WorkspaceID: in.ID, Root: in.Root, Label: in.Label, Home: in.Home, Access: in.Access}
		if in.RootIdentity != nil {
			cmd.RootIdentity = new(in.RootIdentity.value())
		}
		return settings.Add(f.saved(), cmd)
	}),
	"remove": over(func(f facts, in selected) (settings.Delta, error) {
		return settings.Remove(f.saved(), in.WorkspaceID)
	}),
	"exclude": over(func(f facts, in struct {
		WorkspaceID   string   `json:"workspaceId"`
		ExcludedPaths []string `json:"excludedPaths"`
	}) (settings.Delta, error) {
		return settings.Exclude(f.saved(), in.WorkspaceID, in.ExcludedPaths)
	}),
	"access": over(func(f facts, in struct {
		WorkspaceID string           `json:"workspaceId"`
		Access      authority.Access `json:"access"`
	}) (settings.Delta, error) {
		return settings.SetAccess(f.saved(), in.WorkspaceID, in.Access)
	}),
	"history": over(func(f facts, in struct {
		WorkspaceID string `json:"workspaceId"`
		Approved    bool   `json:"approved"`
	}) (settings.Delta, error) {
		return settings.SetHistory(f.saved(), in.WorkspaceID, in.Approved)
	}),
	"rename": over(func(f facts, in struct {
		Name string `json:"name"`
	}) (settings.Delta, error) {
		return settings.Rename(f.saved(), in.Name)
	}),
	"commands": over(func(f facts, in struct {
		Commands authority.Commands `json:"commands"`
	}) (settings.Delta, error) {
		return settings.SetCommands(f.saved(), in.Commands)
	}),
	"policy": over(func(f facts, in struct {
		FilePolicy authority.FilePolicy `json:"filePolicy"`
	}) (settings.Delta, error) {
		return settings.SetPolicy(f.saved(), in.FilePolicy)
	}),
	"check": over(func(f facts, in struct {
		WorkspaceID        string   `json:"workspaceId"`
		ExpectedGeneration uint64   `json:"expectedGeneration"`
		BuildID            string   `json:"buildId"`
		CheckID            string   `json:"checkId"`
		RootIdentity       identity `json:"rootIdentity"`
		Success            bool     `json:"success"`
		WritableByOthers   bool     `json:"writableByOthers"`
		At                 string   `json:"at"`
	}) (settings.Delta, error) {
		return settings.Check(f.saved(), settings.CheckCommand{WorkspaceID: in.WorkspaceID, ExpectedGeneration: in.ExpectedGeneration,
			BuildID: in.BuildID, CheckID: in.CheckID, RootIdentity: in.RootIdentity.value(), Success: in.Success, WritableByOthers: in.WritableByOthers, At: in.At})
	}),
	"bind": over(func(f facts, in struct {
		WorkspaceID      string   `json:"workspaceId"`
		ExpectedRevision uint64   `json:"expectedRevision"`
		ExpectedRoot     string   `json:"expectedRoot"`
		RootIdentity     identity `json:"rootIdentity"`
	}) (settings.Delta, error) {
		return settings.Bind(f.saved(), settings.BindCommand{WorkspaceID: in.WorkspaceID, ExpectedRevision: in.ExpectedRevision,
			ExpectedRoot: in.ExpectedRoot, RootIdentity: in.RootIdentity.value()})
	}),
	"verify": over(verify),
	"uncertain": over(func(f facts, in selected) (settings.Delta, error) {
		return settings.MarkUnknown(f.saved(), in.WorkspaceID)
	}),
	"drift": over(func(f facts, in struct {
		Drifted []observed `json:"drifted"`
	}) (settings.Delta, error) {
		return drift(f, in.Drifted)
	}),
	"load": over(func(f facts, _ struct{}) (settings.Delta, error) {
		return settings.Load(f.saved()), nil
	}),
	// The mark of an unknown file effect goes only through the guard of
	// settings.Reconcile; no command confirms it directly.
	"reconcile": over(func(f facts, in struct {
		Original binding   `json:"original"`
		Open     []binding `json:"open"`
		Revision uint64    `json:"revision"`
		Phase    string    `json:"phase"`
		Retained string    `json:"publication"`
	}) (settings.Delta, error) {
		open := make([]settings.Operation, len(in.Open))
		for i, o := range in.Open {
			open[i] = settings.Operation(o)
		}
		return settings.Reconcile(f.saved(), settings.Settlement{Original: settings.Operation(in.Original), Open: open,
			Revision: in.Revision, Phase: mutation.Phase(in.Phase), Durable: in.Retained == "durable"})
	}),
}

func verify(f facts, in verified) (settings.Delta, error) {
	cmd := settings.VerifyCommand{WorkspaceID: in.WorkspaceID, Profile: in.Profile, RuntimeGeneration: in.RuntimeGeneration, BuildID: in.BuildID,
		Protocol: in.Protocol, CheckID: in.CheckID, CheckedAt: in.CheckedAt, VerifiedAt: in.VerifiedAt, RootIdentity: in.RootIdentity.value(),
		WritableByOthers: in.WritableByOthers, ExpectedGeneration: in.ExpectedGeneration, ExpectedRoot: in.ExpectedRoot}
	if in.GitMetadata != nil {
		var measured *metadata
		if string(in.GitMetadata) != "null" && strict(in.GitMetadata, &measured) != nil {
			return settings.Delta{}, errInput
		}
		cmd.GitMetadata = &settings.Next[authority.GitMetadata]{}
		if measured != nil {
			cmd.GitMetadata.Value = new(authority.GitMetadata(*measured))
		}
	}
	return settings.Verify(f.saved(), cmd)
}

// drift reads what withdrawal needs of the connector from its saved record.
func drift(f facts, drifted []observed) (settings.Delta, error) {
	observations := make([]settings.Observation, len(drifted))
	for i, o := range drifted {
		observations[i] = settings.Observation{WorkspaceID: o.WorkspaceID, Root: o.Root, RootIdentity: o.RootIdentity.value(),
			AccessCheck: o.Evidence.AccessCheck.value(), Verified: verification(o.Evidence.Verified)}
	}
	held := settings.Connector{ConnectUnknown: f.Connect.OutcomeUnknown, AppPending: f.Connector.AppPending()}
	if runtime := f.Connector.Runtime; runtime != nil {
		held.Runtime = settings.Runtime(runtime.State)
	}
	return settings.Withdraw(f.saved(), observations, held)
}

// spell writes a delta with the desktop's field names: an absent name is
// unchanged and null is cleared.
func spell(d settings.Delta) map[string]any {
	out := map[string]any{}
	put(out, "revision", d.Revision)
	put(out, "generation", d.Generation)
	put(out, "name", d.Name)
	put(out, "commands", d.Commands)
	put(out, "filePolicy", d.FilePolicy)
	if w := d.Added; w != nil {
		added := folder{WorkspaceID: w.WorkspaceID, Root: w.Root, Label: w.Label, Access: w.Access, ExcludedPaths: w.ExcludedPaths, GitHistoryApproved: w.GitHistoryApproved}
		if w.RootIdentity != nil {
			added.RootIdentity = new(identity(*w.RootIdentity))
		}
		out["added"] = added
	}
	if d.Removed != "" {
		out["removed"] = d.Removed
	}
	var folders []map[string]any
	for _, f := range d.Folders {
		changed := map[string]any{"workspaceId": f.WorkspaceID}
		put(changed, "access", f.Access)
		put(changed, "excludedPaths", f.ExcludedPaths)
		put(changed, "gitHistoryApproved", f.GitHistoryApproved)
		if f.RootIdentity != nil {
			changed["rootIdentity"] = identity(*f.RootIdentity)
		}
		if f.GitMetadata != nil {
			changed["gitMetadata"] = nil
			if m := f.GitMetadata.Value; m != nil {
				changed["gitMetadata"] = metadata(*m)
			}
		}
		if f.AccessCheck != nil {
			changed["accessCheck"] = nil
			if c := f.AccessCheck.Value; c != nil {
				changed["accessCheck"] = check{CheckID: c.CheckID, BuildID: c.BuildID, ComputerGeneration: c.ComputerGeneration,
					VerifiedAt: c.VerifiedAt, RootIdentity: identity(c.RootIdentity), WritableByOthers: c.WritableByOthers}
			}
		}
		folders = append(folders, changed)
	}
	if folders != nil {
		out["folders"] = folders
	}
	step := map[string]any{}
	put(step, "configured", d.Step.Configured)
	put(step, "reachable", d.Step.Reachable)
	put(step, "outcomeUnknown", d.Step.OutcomeUnknown)
	if v := d.Step.Verified; v != nil {
		step["verified"] = nil
		if v.Value != nil {
			step["verified"] = connector.Verification(*v.Value)
		}
	}
	if v := d.Step.NeedsAction; v != nil {
		step["needsAction"] = v.Value
	}
	if v := d.Step.Unavailable; v != nil {
		step["unavailable"] = v.Value
	}
	if len(step) != 0 {
		out["step"] = step
	}
	if d.DropRuntime {
		out["dropRuntime"] = true
	}
	return out
}

func put[T any](out map[string]any, name string, value *T) {
	if value != nil {
		out[name] = *value
	}
}
