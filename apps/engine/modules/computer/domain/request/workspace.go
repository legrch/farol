package request

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

type selection func(facts, json.RawMessage) (settings.Delta, error)

// over decodes the input of one settings rule.
func over[T any](rule func(facts, T) (settings.Delta, error)) selection {
	return func(read facts, raw json.RawMessage) (settings.Delta, error) {
		var input T
		if strict(raw, &input) != nil {
			return settings.Delta{}, domain.ErrPolicyInput
		}
		return rule(read, input)
	}
}

// selected names the folder a rule is about.
type selected struct {
	WorkspaceID string `json:"workspaceId"`
}

type observed struct {
	WorkspaceID  string   `json:"workspaceId"`
	Root         string   `json:"root"`
	RootIdentity identity `json:"rootIdentity"`
	Evidence     struct {
		AccessCheck *check                 `json:"accessCheck"`
		Verified    *snapshot.Verification `json:"verified"`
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
var choices = map[string]selection{
	"add": over(func(f facts, in struct {
		ID           string           `json:"id"`
		Home         string           `json:"home"`
		Root         string           `json:"root"`
		Label        string           `json:"label"`
		Access       authority.Access `json:"access"`
		RootIdentity *identity        `json:"rootIdentity"`
	}) (settings.Delta, error) {
		cmd := settings.AddCommand{
			WorkspaceID: in.ID,
			Root:        in.Root,
			Label:       in.Label,
			Home:        in.Home,
			Access:      in.Access,
		}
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
		state := f.saved()
		return settings.Check(state, settings.CheckCommand{
			WorkspaceID:        in.WorkspaceID,
			Expected:           state.Evidence(state.Folder(in.WorkspaceID)),
			ExpectedGeneration: in.ExpectedGeneration,
			BuildID:            in.BuildID,
			CheckID:            in.CheckID,
			RootIdentity:       in.RootIdentity.value(),
			Success:            in.Success,
			WritableByOthers:   in.WritableByOthers,
			At:                 in.At,
		})
	}),
	"bind": over(func(f facts, in struct {
		WorkspaceID      string   `json:"workspaceId"`
		ExpectedRevision uint64   `json:"expectedRevision"`
		ExpectedRoot     string   `json:"expectedRoot"`
		RootIdentity     identity `json:"rootIdentity"`
	}) (settings.Delta, error) {
		return settings.Bind(f.saved(), settings.BindCommand{
			WorkspaceID:      in.WorkspaceID,
			ExpectedRevision: in.ExpectedRevision,
			ExpectedRoot:     in.ExpectedRoot,
			RootIdentity:     in.RootIdentity.value(),
		})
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
}

func verify(f facts, in verified) (settings.Delta, error) {
	cmd := settings.VerifyCommand{
		WorkspaceID:        in.WorkspaceID,
		Profile:            in.Profile,
		RuntimeGeneration:  in.RuntimeGeneration,
		BuildID:            in.BuildID,
		Protocol:           in.Protocol,
		CheckID:            in.CheckID,
		CheckedAt:          in.CheckedAt,
		VerifiedAt:         in.VerifiedAt,
		RootIdentity:       in.RootIdentity.value(),
		WritableByOthers:   in.WritableByOthers,
		ExpectedGeneration: in.ExpectedGeneration,
		ExpectedRoot:       in.ExpectedRoot,
	}
	if in.GitMetadata != nil {
		var measured *metadata
		if string(in.GitMetadata) != "null" && strict(in.GitMetadata, &measured) != nil {
			return settings.Delta{}, domain.ErrPolicyInput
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
		observations[i] = settings.Observation{
			WorkspaceID:  o.WorkspaceID,
			Root:         o.Root,
			RootIdentity: o.RootIdentity.value(),
			AccessCheck:  o.Evidence.AccessCheck.value(),
			Verified:     o.Evidence.Verified,
		}
	}
	held := settings.ConnectorRuntime{ConnectUnknown: f.Connect.OutcomeUnknown}
	if runtime := f.Connector.Runtime; runtime != nil {
		held.Runtime = settings.Runtime(runtime.State)
	}
	return settings.Withdraw(f.saved(), observations, held)
}
