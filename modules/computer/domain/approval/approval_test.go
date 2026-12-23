package approval

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/settings"
)

// The rows are recorded from the TypeScript rules by
// tests/unit/computer-approval-rows.test.ts. They are value evidence only.
type row struct {
	Name     string `json:"name"`
	Now      int64  `json:"now"`
	Computer struct {
		ComputerID string               `json:"computerId"`
		Generation uint64               `json:"generation"`
		Commands   authority.Commands   `json:"commands"`
		FilePolicy authority.FilePolicy `json:"filePolicy"`
		Workspaces []struct {
			WorkspaceID        string           `json:"workspaceId"`
			Root               string           `json:"root"`
			Access             authority.Access `json:"access"`
			ExcludedPaths      []string         `json:"excludedPaths"`
			RootIdentity       *identity        `json:"rootIdentity"`
			GitMetadata        *gitMetadata     `json:"gitMetadata"`
			GitHistoryApproved *bool            `json:"gitHistoryApproved"`
			AccessCheck        *struct {
				BuildID            string   `json:"buildId"`
				ComputerGeneration uint64   `json:"computerGeneration"`
				RootIdentity       identity `json:"rootIdentity"`
			} `json:"accessCheck"`
		} `json:"workspaces"`
	} `json:"computer"`
	Readiness struct {
		Reachable      settings.Reachability `json:"reachable"`
		OutcomeUnknown bool                  `json:"outcomeUnknown"`
		Verified       *struct {
			ConfigRevision uint64 `json:"configRevision"`
			BuildID        string `json:"buildId"`
		} `json:"verified"`
	} `json:"readiness"`
	Published     bool   `json:"published"`
	Approval      string `json:"approval"`
	Consent       string `json:"consent"`
	ConsentDigest string `json:"consentDigest"`
}

type identity struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

type gitMetadata struct {
	GitDirectory    string `json:"gitDirectory"`
	CommonDirectory string `json:"commonDirectory"`
}

func (r row) facts() (settings.Computer, settings.Readiness) {
	computer := settings.Computer{ComputerID: r.Computer.ComputerID, Generation: r.Computer.Generation, Commands: r.Computer.Commands, FilePolicy: r.Computer.FilePolicy}
	for _, w := range r.Computer.Workspaces {
		workspace := settings.Workspace{WorkspaceID: w.WorkspaceID, Root: w.Root, Access: w.Access, ExcludedPaths: w.ExcludedPaths, GitHistoryApproved: w.GitHistoryApproved}
		if w.RootIdentity != nil {
			workspace.RootIdentity = &authority.RootIdentity{Device: w.RootIdentity.Device, Inode: w.RootIdentity.Inode}
		}
		if w.GitMetadata != nil {
			workspace.GitMetadata = &authority.GitMetadata{GitDirectory: w.GitMetadata.GitDirectory, CommonDirectory: w.GitMetadata.CommonDirectory}
		}
		if c := w.AccessCheck; c != nil {
			workspace.AccessCheck = &settings.AccessCheck{ComputerGeneration: c.ComputerGeneration, BuildID: c.BuildID, RootIdentity: authority.RootIdentity{Device: c.RootIdentity.Device, Inode: c.RootIdentity.Inode}}
		}
		computer.Workspaces = append(computer.Workspaces, workspace)
	}
	readiness := settings.Readiness{Reachable: r.Readiness.Reachable, OutcomeUnknown: r.Readiness.OutcomeUnknown}
	if v := r.Readiness.Verified; v != nil {
		readiness.Verified = &settings.Verification{ConfigRevision: v.ConfigRevision, BuildID: v.BuildID}
	}
	return computer, readiness
}

func rows(t *testing.T) []row {
	t.Helper()
	raw, err := os.ReadFile("../../../../tests/fixtures/computer-approval-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var out []row
	if err := decoder.Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatal("no rows")
	}
	return out
}

// spell writes the approval as the desktop's JSON.stringify did, so a row
// compares bytes, order included. The one thing the approval does not keep is
// whether an ungranted Git history choice was stated, so that comes from the
// saved folder.
func spell(a authority.Approval, saved []settings.Workspace) string {
	text := func(out []byte, value string) []byte { return quote(out, value) }
	stated := map[string]bool{}
	for _, w := range saved {
		if w.RootIdentity != nil {
			stated[w.WorkspaceID] = w.GitHistoryApproved != nil
		}
	}
	out := text([]byte(`{"ownerId":`), a.OwnerID)
	out = text(append(out, `,"computerId":`...), a.ComputerID)
	out = strconv.AppendUint(append(out, `,"generation":`...), a.Generation, 10)
	out = append(out, `,"workspaces":[`...)
	for i, w := range a.Workspaces {
		if i > 0 {
			out = append(out, ',')
		}
		out = text(append(out, `{"workspaceId":`...), w.WorkspaceID)
		out = text(append(out, `,"root":`...), w.Root)
		out = text(append(out, `,"access":`...), string(w.Access))
		out = text(append(out, `,"rootIdentity":{"device":`...), w.RootIdentity.Device)
		out = text(append(out, `,"inode":`...), w.RootIdentity.Inode)
		out = append(out, '}')
		if stated[w.WorkspaceID] {
			out = strconv.AppendBool(append(out, `,"gitHistoryApproved":`...), w.GitHistoryApproved)
		}
		out = strconv.AppendBool(append(out, `,"shellVerified":`...), w.ShellVerified)
		if w.GitMetadata != nil {
			out = text(append(out, `,"gitMetadata":{"gitDirectory":`...), w.GitMetadata.GitDirectory)
			out = text(append(out, `,"commonDirectory":`...), w.GitMetadata.CommonDirectory)
			out = append(out, '}')
		}
		out = append(out, '}')
	}
	out = append(out, `],"excludedPaths":[`...)
	for i, x := range a.ExcludedPaths {
		if i > 0 {
			out = append(out, ',')
		}
		out = text(append(out, `{"workspaceId":`...), x.WorkspaceID)
		out = text(append(out, `,"path":`...), x.Path)
		out = append(out, '}')
	}
	var capabilities []string
	for _, c := range a.Capabilities {
		capabilities = append(capabilities, string(c))
	}
	out = list(append(out, `],"capabilities":`...), capabilities)
	out = text(append(out, `,"network":`...), string(a.Network))
	out = text(append(out, `,"commands":`...), string(a.Commands))
	if a.FilePolicy != authority.LegacyProtectedFiles {
		out = text(append(out, `,"filePolicy":`...), string(a.FilePolicy))
	}
	out = strconv.AppendInt(append(out, `,"expiresAt":`...), a.ExpiresAt.UnixMilli(), 10)
	return string(append(out, '}'))
}

func TestDeriveReplaysDesktopRows(t *testing.T) {
	for _, r := range rows(t) {
		t.Run(r.Name, func(t *testing.T) {
			computer, readiness := r.facts()
			before, _ := r.facts()
			got := Derive(computer, readiness, time.UnixMilli(r.Now))
			if text := spell(got.Approval, computer.Workspaces); text != r.Approval {
				t.Fatalf("approval\n got %s\nwant %s", text, r.Approval)
			}
			if got.Unbound == r.Published {
				t.Fatalf("unbound %v, desktop published %v", got.Unbound, r.Published)
			}
			for _, x := range got.Approval.ExcludedPaths {
				if x.RestrictionSource != authority.ComputerApprovalSource {
					t.Fatal("exclusion lost its provenance")
				}
			}
			if !reflect.DeepEqual(computer, before) {
				t.Fatal("saved settings were changed")
			}
		})
	}
}

// The wire path carries whole milliseconds and empty lists as nil; a derived
// approval must equal what the same bytes parse to.
func TestDeriveMatchesWireShape(t *testing.T) {
	got := Derive(settings.Computer{Commands: authority.WorkspaceCommands}, settings.Readiness{}, time.Unix(5, 1_999_999))
	if got.Unbound || !got.Approval.NoAccess() || got.Approval.Workspaces != nil || got.Approval.Capabilities != nil || got.Approval.ExcludedPaths != nil {
		t.Fatalf("empty selection: %+v", got)
	}
	if want := time.UnixMilli(5001).Add(authority.TaskGrantLifetime).UTC(); got.Approval.ExpiresAt != want {
		t.Fatalf("expiry %v, want %v", got.Approval.ExpiresAt, want)
	}
}

// A derived approval is a snapshot: changing the saved values later must not
// change what was derived.
func TestDeriveCopiesSavedEvidence(t *testing.T) {
	computer := settings.Computer{Workspaces: []settings.Workspace{{
		WorkspaceID:   "work",
		RootIdentity:  &authority.RootIdentity{Device: "1", Inode: "2"},
		GitMetadata:   &authority.GitMetadata{GitDirectory: "/work/.git"},
		ExcludedPaths: []string{"/work/private"},
	}}}
	got := Derive(computer, settings.Readiness{}, time.Unix(1, 0))
	computer.Workspaces[0].GitMetadata.GitDirectory = "/other"
	computer.Workspaces[0].ExcludedPaths[0] = "/other"
	if got.Approval.Workspaces[0].GitMetadata.GitDirectory != "/work/.git" || got.Approval.ExcludedPaths[0].Path != "/work/private" {
		t.Fatal("derived approval aliases the saved settings")
	}
}
