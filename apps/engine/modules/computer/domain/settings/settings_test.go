package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The rows were recorded from the TypeScript service while it still decided.
// They are value evidence only, and nothing records them again.
type row struct {
	Name      string                 `json:"name"`
	State     savedState             `json:"state"`
	Command   command                `json:"command"`
	Refusal   domain.SettingsRefusal `json:"refusal"`
	Unchanged bool                   `json:"unchanged"`
	Patch     json.RawMessage        `json:"patch"`
}

type savedState struct {
	Revision uint64 `json:"revision"`
	Computer struct {
		ComputerID string               `json:"computerId"`
		Generation uint64               `json:"generation"`
		Name       string               `json:"name"`
		Commands   authority.Commands   `json:"commands"`
		FilePolicy authority.FilePolicy `json:"filePolicy"`
		Workspaces []folderRow          `json:"workspaces"`
	} `json:"computer"`
	Step struct {
		Configured     bool                  `json:"configured"`
		Reachable      snapshot.Reachability `json:"reachable"`
		Verified       *verificationRow      `json:"verified"`
		NeedsAction    *string               `json:"needsAction"`
		Unavailable    *string               `json:"unavailable"`
		OutcomeUnknown bool                  `json:"outcomeUnknown"`
	} `json:"step"`
}

type identityRow struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

type metadataRow struct {
	GitDirectory    string `json:"gitDirectory"`
	CommonDirectory string `json:"commonDirectory"`
}

type checkRow struct {
	CheckID            string      `json:"checkId,omitempty"`
	BuildID            string      `json:"buildId"`
	ComputerGeneration uint64      `json:"computerGeneration"`
	VerifiedAt         string      `json:"verifiedAt"`
	RootIdentity       identityRow `json:"rootIdentity"`
	WritableByOthers   bool        `json:"writableByOthers,omitempty"`
}

type folderRow struct {
	WorkspaceID        string           `json:"workspaceId"`
	Root               string           `json:"root"`
	Label              string           `json:"label"`
	Access             authority.Access `json:"access"`
	ExcludedPaths      []string         `json:"excludedPaths"`
	RootIdentity       *identityRow     `json:"rootIdentity,omitempty"`
	GitMetadata        *metadataRow     `json:"gitMetadata,omitempty"`
	GitHistoryApproved *bool            `json:"gitHistoryApproved,omitempty"`
	AccessCheck        *checkRow        `json:"accessCheck"`
}

type verificationRow struct {
	Profile           string  `json:"profile"`
	ConfigRevision    uint64  `json:"configRevision"`
	WorkspaceID       *string `json:"workspaceId"`
	RuntimeGeneration string  `json:"runtimeGeneration"`
	BuildID           string  `json:"buildId"`
	Protocol          string  `json:"protocol"`
	VerifiedAt        string  `json:"verifiedAt"`
}

type command struct {
	Kind               string               `json:"kind"`
	WorkspaceID        string               `json:"workspaceId"`
	ID                 string               `json:"id"`
	Home               string               `json:"home"`
	Root               string               `json:"root"`
	Label              string               `json:"label"`
	Access             authority.Access     `json:"access"`
	ExcludedPaths      []string             `json:"excludedPaths"`
	Approved           bool                 `json:"approved"`
	Name               string               `json:"name"`
	Commands           authority.Commands   `json:"commands"`
	FilePolicy         authority.FilePolicy `json:"filePolicy"`
	ExpectedGeneration *uint64              `json:"expectedGeneration"`
	ExpectedRevision   uint64               `json:"expectedRevision"`
	ExpectedRoot       *string              `json:"expectedRoot"`
	BuildID            string               `json:"buildId"`
	CheckID            string               `json:"checkId"`
	RootIdentity       *identityRow         `json:"rootIdentity"`
	Success            bool                 `json:"success"`
	WritableByOthers   bool                 `json:"writableByOthers"`
	At                 string               `json:"at"`
	CheckedAt          string               `json:"checkedAt"`
	VerifiedAt         string               `json:"verifiedAt"`
	Profile            string               `json:"profile"`
	RuntimeGeneration  string               `json:"runtimeGeneration"`
	Protocol           string               `json:"protocol"`
	GitMetadata        json.RawMessage      `json:"gitMetadata"`
	Drifted            []struct {
		WorkspaceID  string      `json:"workspaceId"`
		Root         string      `json:"root"`
		RootIdentity identityRow `json:"rootIdentity"`
		Evidence     struct {
			AccessCheck *checkRow        `json:"accessCheck"`
			Verified    *verificationRow `json:"verified"`
		} `json:"evidence"`
	} `json:"drifted"`
	Connector struct {
		Runtime        Runtime `json:"runtime"`
		ConnectUnknown bool    `json:"connectUnknown"`
	} `json:"connector"`
}

func (i identityRow) value() authority.RootIdentity {
	return authority.RootIdentity{
		Device: i.Device,
		Inode:  i.Inode,
	}
}

func (c *checkRow) value() *snapshot.AccessCheck {
	if c == nil {
		return nil
	}
	return &snapshot.AccessCheck{
		CheckID:            c.CheckID,
		ComputerGeneration: c.ComputerGeneration,
		BuildID:            c.BuildID,
		VerifiedAt:         c.VerifiedAt,
		RootIdentity:       c.RootIdentity.value(),
		WritableByOthers:   c.WritableByOthers,
	}
}

func (v *verificationRow) value() *snapshot.Verification {
	if v == nil {
		return nil
	}
	out := snapshot.Verification(*v)
	return &out
}

func (s savedState) value() State {
	computer := snapshot.Computer{
		ComputerID: s.Computer.ComputerID,
		Generation: s.Computer.Generation,
		Name:       s.Computer.Name,
		Commands:   s.Computer.Commands,
		FilePolicy: s.Computer.FilePolicy,
	}
	for _, w := range s.Computer.Workspaces {
		folder := snapshot.Workspace{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Label:              w.Label,
			Access:             w.Access,
			ExcludedPaths:      append([]string{}, w.ExcludedPaths...),
			GitHistoryApproved: w.GitHistoryApproved,
			AccessCheck:        w.AccessCheck.value(),
		}
		if w.RootIdentity != nil {
			folder.RootIdentity = new(w.RootIdentity.value())
		}
		if w.GitMetadata != nil {
			folder.GitMetadata = new(authority.GitMetadata(*w.GitMetadata))
		}
		computer.Workspaces = append(computer.Workspaces, folder)
	}
	return State{
		Revision: s.Revision,
		Computer: computer,
		Step: snapshot.Readiness{
			Configured:     s.Step.Configured,
			Reachable:      s.Step.Reachable,
			Verified:       s.Step.Verified.value(),
			NeedsAction:    s.Step.NeedsAction,
			Unavailable:    s.Step.Unavailable,
			OutcomeUnknown: s.Step.OutcomeUnknown,
		},
	}
}

func (c command) run(t *testing.T, state State) (Delta, error) {
	t.Helper()
	switch c.Kind {
	case "add":
		cmd := AddCommand{
			WorkspaceID: c.ID,
			Root:        c.Root,
			Label:       c.Label,
			Home:        c.Home,
			Access:      c.Access,
		}
		if c.RootIdentity != nil {
			cmd.RootIdentity = new(c.RootIdentity.value())
		}
		return Add(state, cmd)
	case "remove":
		return Remove(state, c.WorkspaceID)
	case "exclude":
		return Exclude(state, c.WorkspaceID, c.ExcludedPaths)
	case "access":
		return SetAccess(state, c.WorkspaceID, c.Access)
	case "history":
		return SetHistory(state, c.WorkspaceID, c.Approved)
	case "rename":
		return Rename(state, c.Name)
	case "commands":
		return SetCommands(state, c.Commands)
	case "policy":
		return SetPolicy(state, c.FilePolicy)
	case "check":
		return Check(state, CheckCommand{
			WorkspaceID:        c.WorkspaceID,
			Expected:           state.Evidence(state.Folder(c.WorkspaceID)),
			ExpectedGeneration: *c.ExpectedGeneration,
			BuildID:            c.BuildID,
			CheckID:            c.CheckID,
			RootIdentity:       c.RootIdentity.value(),
			Success:            c.Success,
			WritableByOthers:   c.WritableByOthers,
			At:                 c.At,
		})
	case "bind":
		return Bind(state, BindCommand{
			WorkspaceID:      c.WorkspaceID,
			ExpectedRevision: c.ExpectedRevision,
			ExpectedRoot:     *c.ExpectedRoot,
			RootIdentity:     c.RootIdentity.value(),
		})
	case "verify":
		cmd := VerifyCommand{
			WorkspaceID:        c.WorkspaceID,
			Profile:            c.Profile,
			RuntimeGeneration:  c.RuntimeGeneration,
			BuildID:            c.BuildID,
			Protocol:           c.Protocol,
			CheckID:            c.CheckID,
			CheckedAt:          c.CheckedAt,
			VerifiedAt:         c.VerifiedAt,
			RootIdentity:       c.RootIdentity.value(),
			WritableByOthers:   c.WritableByOthers,
			ExpectedGeneration: c.ExpectedGeneration,
			ExpectedRoot:       c.ExpectedRoot,
		}
		if c.GitMetadata != nil {
			var measured *metadataRow
			if err := json.Unmarshal(c.GitMetadata, &measured); err != nil {
				t.Fatal(err)
			}
			cmd.GitMetadata = &Next[authority.GitMetadata]{}
			if measured != nil {
				cmd.GitMetadata.Value = new(authority.GitMetadata(*measured))
			}
		}
		return Verify(state, cmd)
	case "uncertain":
		return MarkUnknown(state, c.WorkspaceID)
	case "drift":
		var observations []Observation
		for _, o := range c.Drifted {
			observations = append(observations, Observation{
				WorkspaceID:  o.WorkspaceID,
				Root:         o.Root,
				RootIdentity: o.RootIdentity.value(),
				AccessCheck:  o.Evidence.AccessCheck.value(),
				Verified:     o.Evidence.Verified.value(),
			})
		}
		return Withdraw(state, observations, ConnectorRuntime{
			Runtime:        c.Connector.Runtime,
			ConnectUnknown: c.Connector.ConnectUnknown,
		})
	case "load":
		return settle(state, state), nil
	}
	t.Fatalf("unknown command %q", c.Kind)
	return Delta{}, nil
}

func put[T any](out map[string]any, name string, value *T) {
	if value != nil {
		out[name] = *value
	}
}

func metadataJSON(value *authority.GitMetadata) any {
	if value == nil {
		return nil
	}
	return metadataRow(*value)
}

func checkJSON(value *snapshot.AccessCheck) any {
	if value == nil {
		return nil
	}
	return checkRow{
		CheckID:            value.CheckID,
		BuildID:            value.BuildID,
		ComputerGeneration: value.ComputerGeneration,
		VerifiedAt:         value.VerifiedAt,
		RootIdentity:       identityRow(value.RootIdentity),
		WritableByOthers:   value.WritableByOthers,
	}
}

// spell writes a delta with the desktop's field names: an absent name is
// unchanged and null is cleared.
func spell(d Delta) map[string]any {
	out := map[string]any{}
	put(out, "revision", d.Revision)
	put(out, "generation", d.Generation)
	put(out, "name", d.Name)
	put(out, "commands", d.Commands)
	put(out, "filePolicy", d.FilePolicy)
	if w := d.Added; w != nil {
		added := folderRow{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Label:              w.Label,
			Access:             w.Access,
			ExcludedPaths:      w.ExcludedPaths,
			GitHistoryApproved: w.GitHistoryApproved,
		}
		if w.RootIdentity != nil {
			added.RootIdentity = new(identityRow(*w.RootIdentity))
		}
		out["added"] = added
	}
	if d.Removed != "" {
		out["removed"] = d.Removed
	}
	var folders []map[string]any
	for _, f := range d.Folders {
		folder := map[string]any{"workspaceId": f.WorkspaceID}
		put(folder, "access", f.Access)
		put(folder, "excludedPaths", f.ExcludedPaths)
		put(folder, "gitHistoryApproved", f.GitHistoryApproved)
		if f.RootIdentity != nil {
			folder["rootIdentity"] = identityRow(*f.RootIdentity)
		}
		if f.GitMetadata != nil {
			folder["gitMetadata"] = metadataJSON(f.GitMetadata.Value)
		}
		if f.AccessCheck != nil {
			folder["accessCheck"] = checkJSON(f.AccessCheck.Value)
		}
		folders = append(folders, folder)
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
			step["verified"] = verificationRow(*v.Value)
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

func decoded(t *testing.T, raw []byte) any {
	t.Helper()
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func rows(t *testing.T) []row {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/computer-settings-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var table struct {
		Schema string `json:"schema"`
		Cases  []row  `json:"cases"`
	}
	if err := decoder.Decode(&table); err != nil {
		t.Fatal(err)
	}
	if table.Schema != "farol.computer-settings-cases/1" || len(table.Cases) == 0 {
		t.Fatal("not the settings table", table.Schema)
	}
	return table.Cases
}

func TestRulesReplayDesktopRows(t *testing.T) {
	for _, r := range rows(t) {
		t.Run(r.Name, func(t *testing.T) {
			state := r.State.value()
			delta, err := r.Command.run(t, state)
			if !reflect.DeepEqual(state, r.State.value()) {
				t.Fatal("the saved state was changed")
			}
			var refusal domain.SettingsRefusal
			if err != nil && !errors.As(err, &refusal) {
				t.Fatal("unclassified failure", err)
			}
			if refusal != r.Refusal {
				t.Fatalf("refusal %q, want %q", refusal, r.Refusal)
			}
			if (err != nil || r.Unchanged) != reflect.DeepEqual(delta, Delta{}) {
				t.Fatalf("unchanged %v, refusal %q, delta %v", r.Unchanged, r.Refusal, spell(delta))
			}
			if r.Patch == nil {
				return
			}
			got, err := json.Marshal(spell(delta))
			if err != nil {
				t.Fatal(err)
			}
			want := decoded(t, r.Patch)
			if !reflect.DeepEqual(decoded(t, got), want) {
				t.Fatalf("patch\n got %s\nwant %v", got, want)
			}
		})
	}
}

// A refusal declared here without a desktop row would be a rule nothing pins.
func TestEveryRefusalHasARow(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../errors.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The desktop made no list full, so its frozen rows have none:
	// TestAFullListOfFoldersRefusesAnother pins that one. Nor did it ask when a
	// check began: TestVerifyEndsNoMarkMadeDuringIt does. The rows have no change of
	// a Codex host: TestWhichHostMayReplaceAProvenOne pins the refusal of one, and
	// TestACheckOfTheSavedCodexIsNoneOfAnother that of a check that is late.
	// TestClaudeRule covers both Claude refusals in domain/request.
	seen := map[domain.SettingsRefusal]bool{
		domain.ErrClaudeFolderRequired:    true,
		domain.ErrClaudeFolderNotApproved: true,
		domain.ErrFoldersFull:             true,
		domain.ErrCheckOutdated:           true,
		domain.ErrHostIncompatible:        true,
		domain.ErrAuthorityMoved:          true,
	}
	for _, r := range rows(t) {
		seen[r.Refusal] = true
	}
	declared := 0
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if !ok {
			return true
		}
		// The fallback code and the list of what a rule may answer are no rule.
		if kind, typed := spec.Type.(*ast.Ident); !typed || kind.Name != "SettingsRefusal" {
			return true
		}
		for _, value := range spec.Values {
			code, err := strconv.Unquote(value.(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			declared++
			if !seen[domain.SettingsRefusal(code)] {
				t.Error("no row refuses with", code)
			}
		}
		return true
	})
	if declared == 0 {
		t.Fatal("no refusal declared")
	}
}
