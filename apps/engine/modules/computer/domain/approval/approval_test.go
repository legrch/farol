package approval

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// The rows were recorded from the TypeScript rules before Go decided, and are
// frozen. They are value evidence only.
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
		Reachable      snapshot.Reachability `json:"reachable"`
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

func (r row) facts() (snapshot.Computer, snapshot.Readiness) {
	computer := snapshot.Computer{
		ComputerID: r.Computer.ComputerID,
		Generation: r.Computer.Generation,
		Commands:   r.Computer.Commands,
		FilePolicy: r.Computer.FilePolicy,
	}
	for _, w := range r.Computer.Workspaces {
		workspace := snapshot.Workspace{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Access:             w.Access,
			ExcludedPaths:      w.ExcludedPaths,
			GitHistoryApproved: w.GitHistoryApproved,
		}
		if w.RootIdentity != nil {
			workspace.RootIdentity = &authority.RootIdentity{
				Device: w.RootIdentity.Device,
				Inode:  w.RootIdentity.Inode,
			}
		}
		if w.GitMetadata != nil {
			workspace.GitMetadata = &authority.GitMetadata{
				GitDirectory:    w.GitMetadata.GitDirectory,
				CommonDirectory: w.GitMetadata.CommonDirectory,
			}
		}
		if c := w.AccessCheck; c != nil {
			workspace.AccessCheck = &snapshot.AccessCheck{
				ComputerGeneration: c.ComputerGeneration,
				BuildID:            c.BuildID,
				RootIdentity: authority.RootIdentity{
					Device: c.RootIdentity.Device,
					Inode:  c.RootIdentity.Inode,
				},
			}
		}
		computer.Workspaces = append(computer.Workspaces, workspace)
	}
	readiness := snapshot.Readiness{
		Reachable:      r.Readiness.Reachable,
		OutcomeUnknown: r.Readiness.OutcomeUnknown,
	}
	if v := r.Readiness.Verified; v != nil {
		readiness.Verified = &snapshot.Verification{
			ConfigRevision: v.ConfigRevision,
			BuildID:        v.BuildID,
		}
	}
	return computer, readiness
}

func rows(t *testing.T) []row {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../tests/fixtures/computer-approval-cases.json")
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
func spell(a authority.Approval, saved []snapshot.Workspace) string {
	stated := map[string]bool{}
	for _, w := range saved {
		if w.RootIdentity != nil {
			stated[w.WorkspaceID] = w.GitHistoryApproved != nil
		}
	}
	out := codec.Quote([]byte(`{"ownerId":`), a.OwnerID)
	out = codec.Quote(append(out, `,"computerId":`...), a.ComputerID)
	out = strconv.AppendUint(append(out, `,"generation":`...), a.Generation, 10)
	out = append(out, `,"workspaces":[`...)
	for i, w := range a.Workspaces {
		if i > 0 {
			out = append(out, ',')
		}
		out = codec.Quote(append(out, `{"workspaceId":`...), w.WorkspaceID)
		out = codec.Quote(append(out, `,"root":`...), w.Root)
		out = codec.Quote(append(out, `,"access":`...), string(w.Access))
		out = codec.Quote(append(out, `,"rootIdentity":{"device":`...), w.RootIdentity.Device)
		out = codec.Quote(append(out, `,"inode":`...), w.RootIdentity.Inode)
		out = append(out, '}')
		if stated[w.WorkspaceID] {
			out = strconv.AppendBool(append(out, `,"gitHistoryApproved":`...), w.GitHistoryApproved)
		}
		out = strconv.AppendBool(append(out, `,"shellVerified":`...), w.ShellVerified)
		if w.GitMetadata != nil {
			out = codec.Quote(append(out, `,"gitMetadata":{"gitDirectory":`...), w.GitMetadata.GitDirectory)
			out = codec.Quote(append(out, `,"commonDirectory":`...), w.GitMetadata.CommonDirectory)
			out = append(out, '}')
		}
		out = append(out, '}')
	}
	out = append(out, `],"excludedPaths":[`...)
	for i, x := range a.ExcludedPaths {
		if i > 0 {
			out = append(out, ',')
		}
		out = codec.Quote(append(out, `{"workspaceId":`...), x.WorkspaceID)
		out = codec.Quote(append(out, `,"path":`...), x.Path)
		out = append(out, '}')
	}
	var capabilities []string
	for _, c := range a.Capabilities {
		capabilities = append(capabilities, string(c))
	}
	out = list(append(out, `],"capabilities":`...), capabilities)
	out = codec.Quote(append(out, `,"network":`...), string(a.Network))
	out = codec.Quote(append(out, `,"commands":`...), string(a.Commands))
	if a.FilePolicy != authority.LegacyProtectedFiles {
		out = codec.Quote(append(out, `,"filePolicy":`...), string(a.FilePolicy))
	}
	out = strconv.AppendInt(append(out, `,"expiresAt":`...), a.ExpiresAt.UnixMilli(), 10)
	return string(append(out, '}'))
}

func TestFolderProven(t *testing.T) {
	root := authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	check := &snapshot.AccessCheck{
		ComputerGeneration: 4,
		BuildID:            "current",
		RootIdentity:       root,
	}
	ready := snapshot.Readiness{
		Reachable: snapshot.Reachable,
		Verified: &snapshot.Verification{
			ConfigRevision: 4,
			BuildID:        "current",
		},
	}
	unknown, offline, stale := ready, ready, ready
	unknown.OutcomeUnknown = true
	offline.Reachable = snapshot.Unreachable
	stale.Verified = &snapshot.Verification{
		ConfigRevision: 3,
		BuildID:        "current",
	}
	for _, row := range []struct {
		name     string
		commands authority.Commands
		policy   authority.FilePolicy
		check    *snapshot.AccessCheck
		ready    snapshot.Readiness
		want     bool
	}{
		{"Full", authority.FullCommands, authority.RootScopedFiles, check, ready, true},
		{"restricted", authority.WorkspaceCommands, authority.RootScopedFiles, check, ready, true},
		{"no commands", authority.NoCommands, authority.RootScopedFiles, check, ready, true},
		{"legacy", authority.WorkspaceCommands, authority.LegacyProtectedFiles, check, ready, true},
		{"another build", authority.WorkspaceCommands, authority.RootScopedFiles, &snapshot.AccessCheck{
			ComputerGeneration: 4,
			BuildID:            "old",
			RootIdentity:       root,
		}, ready, false},
		{"another generation", authority.WorkspaceCommands, authority.RootScopedFiles, &snapshot.AccessCheck{
			ComputerGeneration: 3,
			BuildID:            "current",
			RootIdentity:       root,
		}, ready, false},
		{"another folder", authority.WorkspaceCommands, authority.RootScopedFiles, &snapshot.AccessCheck{
			ComputerGeneration: 4,
			BuildID:            "current",
		}, ready, false},
		{"no check", authority.WorkspaceCommands, authority.RootScopedFiles, nil, ready, false},
		{"unknown outcome", authority.WorkspaceCommands, authority.RootScopedFiles, check, unknown, false},
		{"unreachable", authority.WorkspaceCommands, authority.RootScopedFiles, check, offline, false},
		{"stale verification", authority.WorkspaceCommands, authority.RootScopedFiles, check, stale, false},
	} {
		t.Run(row.name, func(t *testing.T) {
			computer := snapshot.Computer{
				Generation: 4,
				Commands:   row.commands,
				FilePolicy: row.policy,
			}
			workspace := snapshot.Workspace{
				RootIdentity: &root,
				AccessCheck:  row.check,
			}
			if got := FolderProven(computer, row.ready, workspace); got != row.want {
				t.Fatalf("folder proven = %t, want %t", got, row.want)
			}
		})
	}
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
	got := Derive(snapshot.Computer{Commands: authority.WorkspaceCommands}, snapshot.Readiness{}, time.Unix(5, 1_999_999))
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
	computer := snapshot.Computer{Workspaces: []snapshot.Workspace{{
		WorkspaceID: "work",
		RootIdentity: &authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
		GitMetadata:   &authority.GitMetadata{GitDirectory: "/work/.git"},
		ExcludedPaths: []string{"/work/private"},
	}}}
	got := Derive(computer, snapshot.Readiness{}, time.Unix(1, 0))
	computer.Workspaces[0].GitMetadata.GitDirectory = "/other"
	computer.Workspaces[0].ExcludedPaths[0] = "/other"
	if got.Approval.Workspaces[0].GitMetadata.GitDirectory != "/work/.git" || got.Approval.ExcludedPaths[0].Path != "/work/private" {
		t.Fatal("derived approval aliases the saved settings")
	}
}

func TestOnlyABoundSelectionWithinTheLimitsIsPublishable(t *testing.T) {
	of := func(unbound bool, workspaces, exclusions int) Derived {
		return Derived{
			Unbound: unbound,
			Approval: authority.Approval{
				Workspaces:    make([]authority.ApprovedWorkspace, workspaces),
				ExcludedPaths: make([]authority.Exclusion, exclusions),
			},
		}
	}
	for name, c := range map[string]struct {
		derived Derived
		want    bool
	}{
		"explicit empty":          {of(false, 0, 0), true},
		"unbound":                 {of(true, 0, 0), false},
		"at both limits":          {of(false, authority.ApprovedWorkspaces, authority.ApprovedExclusions), true},
		"one folder above":        {of(false, authority.ApprovedWorkspaces+1, authority.ApprovedExclusions), false},
		"one excluded path above": {of(false, authority.ApprovedWorkspaces, authority.ApprovedExclusions+1), false},
	} {
		if got := c.derived.Publishable(); got != c.want {
			t.Errorf("%s: publishable %v", name, got)
		}
	}
}
