//go:build darwin || linux

// The thirty-third folder and the thirty-third excluded path, over the composed
// core of recovery_test.go.
package settings_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	folderrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/folder"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// another is a new folder of this test as the picker measures it.
func another(t *testing.T, base string, n int) (string, authority.RootIdentity) {
	t.Helper()
	root := filepath.Join(base, fmt.Sprint("folder", n))
	must(t, os.Mkdir(root, 0o700))
	identity, err := folderrepo.Roots{}.IdentifyRoot(root)
	must(t, err)
	return root, identity
}

// add is the window adding a picked folder.
func (c *composed) add(operation, root string, identity authority.RootIdentity) wire.ComputerAuthorityChanged {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.add-workspace","access":"read"}`,
		"add": map[string]any{
			"access": "read",
			"picked": map[string]any{
				"answer":   "chosen",
				"root":     root,
				"label":    "More",
				"identity": map[string]any{"device": identity.Device, "inode": identity.Inode},
			},
		}})
	must(c.t, err)
	outcome, err := c.change["computer.authority.change"].Handle(context.Background(),
		envelope.Request{
			OperationID: operation,
			Body:        body,
		})
	must(c.t, err)
	var changed wire.ComputerAuthorityChanged
	must(c.t, json.Unmarshal(outcome.Data, &changed))
	return changed
}

// full is a composed core with as many folders as a publication serves.
func full(t *testing.T) (*composed, string) {
	t.Helper()
	c := compose(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	for i := 2; i <= authority.ApprovedWorkspaces; i++ {
		root, identity := another(t, base, i)
		added := c.owner.Record(context.Background(), request.Added(settings.AddCommand{
			WorkspaceID:  fmt.Sprintf("00000000-0000-4000-8000-%012d", i+100),
			Root:         root,
			Label:        "More",
			Home:         "/nonexistent-home",
			Access:       authority.ReadAccess,
			RootIdentity: &identity,
		}))
		if added.Status != connector.RecordDone {
			t.Fatal(i, added.Status, added.Code)
		}
	}
	return c, base
}

func (c *composed) folderCount() int { return len(c.saved().List("computer.workspaces")) }

func TestTheThirtyThirdFolderIsRefusedAndNothingIsLost(t *testing.T) {
	c, base := full(t)
	if state := c.next(); c.folderCount() != 32 || !c.served(state) || !c.readable() {
		t.Fatal("a full list is not served", c.folderCount(), state.Served)
	}
	root, identity := another(t, base, 33)
	got := c.add("one-more", root, identity)
	if got.Status != "refused" || got.Code == nil || *got.Code != "WORKSPACE_LIMIT_REACHED" {
		t.Fatalf("%s %v", got.Status, got.Code)
	}
	if state := c.next(); c.folderCount() != 32 || !c.served(state) || !c.readable() {
		t.Fatal("the refused add took something away", c.folderCount(), state.Served)
	}
}

// A document that already holds more folders than a publication serves keeps
// opening and keeps taking changes: nothing of it is served until it is short
// enough again.
func TestALongerDocumentStillOpensAndCanBeShortened(t *testing.T) {
	ctx := context.Background()
	c, base := full(t)
	root, identity := another(t, base, 33)
	const extra = "00000000-0000-4000-8000-000000000999"
	longer := c.owner.Change(ctx, request.Change{Edit: func(d *document.Object) (*document.Object, error) {
		f, err := document.Decode([]byte(`{"workspaceId":"` + extra + `","root":"` + root + `","label":"More","access":"read",` +
			`"excludedPaths":[],"rootIdentity":{"device":"` + identity.Device + `","inode":"` + identity.Inode + `"}}`))
		if err != nil {
			return nil, err
		}
		return d.With("revision", d.Count("revision")+1).
			With("computer.generation", d.Count("computer.generation")+1).
			With("computer.workspaces", append(d.List("computer.workspaces"), f)), nil
	}})
	if longer.Status != settingscap.Done || c.folderCount() != 33 {
		t.Fatal(longer.Status, longer.Code, c.folderCount())
	}
	if state := c.next(); state.Served != "none" || c.readable() {
		t.Fatal("served", state.Served)
	}
	if opened := c.owner.Publish(ctx, settingscap.Left{}); opened.Status != settingscap.Done {
		t.Fatal(opened.Status, opened.Code)
	}
	removed := c.owner.Change(ctx, request.Change{Rule: settings.Ruled(func(s settings.State) (settings.Delta, error) {
		return settings.Remove(s, extra)
	})})
	if removed.Status != settingscap.Done {
		t.Fatal(removed.Status, removed.Code)
	}
	if state := c.next(); !c.served(state) || !c.readable() {
		t.Fatal("not served again", state.Served)
	}
}

const secondFolder = "00000000-0000-4000-8000-000000000102"

// two is a composed core with a second folder, and the roots of both.
func two(t *testing.T) (*composed, map[string]string) {
	t.Helper()
	c := compose(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	root, identity := another(t, base, 2)
	added := c.owner.Record(context.Background(), request.Added(settings.AddCommand{
		WorkspaceID:  secondFolder,
		Root:         root,
		Label:        "More",
		Home:         "/nonexistent-home",
		Access:       authority.ReadAccess,
		RootIdentity: &identity,
	}))
	if added.Status != connector.RecordDone {
		t.Fatal(added.Status, added.Code)
	}
	return c, map[string]string{
		composedFolder: filepath.Join(c.base, "home", "work"),
		secondFolder:   root,
	}
}

func inside(root string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s/p%d", root, i)
	}
	return out
}

// exclude is the window replacing the excluded paths of a folder.
func (c *composed) exclude(operation, id string, paths []string) wire.ComputerAuthorityChanged {
	c.t.Helper()
	input, err := json.Marshal(map[string]any{
		"workspaceId":   id,
		"excludedPaths": paths,
	})
	must(c.t, err)
	command, err := json.Marshal(map[string]any{
		"kind":          "computer.update-exclusions",
		"workspaceId":   id,
		"excludedPaths": paths,
	})
	must(c.t, err)
	body, err := json.Marshal(map[string]any{"command": string(command),
		"change": map[string]any{"kind": "exclude", "now": "2026-12-24T09:00:00.000Z", "input": string(input)}})
	must(c.t, err)
	outcome, err := c.change["computer.authority.change"].Handle(context.Background(),
		envelope.Request{
			OperationID: operation,
			Body:        body,
		})
	must(c.t, err)
	var changed wire.ComputerAuthorityChanged
	must(c.t, json.Unmarshal(outcome.Data, &changed))
	return changed
}

func TestAnExcludedPathPastThePublicationsIsRefusedAndNothingIsLost(t *testing.T) {
	c, roots := two(t)
	if got := c.exclude("first", composedFolder, inside(roots[composedFolder], 20)); got.Status != "done" {
		t.Fatalf("%+v", got)
	}
	got := c.exclude("past", secondFolder, inside(roots[secondFolder], 13))
	if got.Status != "refused" || got.Code == nil || *got.Code != "SETTINGS_INPUT_INVALID" {
		t.Fatalf("%s %v", got.Status, got.Code)
	}
	if state := c.next(); !c.served(state) || !c.readable() {
		t.Fatal("the refused change took something away", state.Served)
	}
	if got := c.exclude("last", secondFolder, inside(roots[secondFolder], 12)); got.Status != "done" {
		t.Fatalf("%+v", got)
	}
	if state := c.next(); !c.served(state) || !c.readable() {
		t.Fatal("32 in all are not served", state.Served)
	}
}

// A document that already holds more keeps opening and can be shortened.
func TestADocumentWithMoreExcludedPathsStillOpens(t *testing.T) {
	ctx := context.Background()
	c, roots := two(t)
	longer := c.owner.Change(ctx, request.Change{Edit: func(d *document.Object) (*document.Object, error) {
		folders := []any{}
		for _, member := range d.List("computer.workspaces") {
			f := member.(*document.Object)
			paths := []any{}
			for _, path := range inside(roots[f.Text("workspaceId")], 17) {
				paths = append(paths, path)
			}
			folders = append(folders, f.With("excludedPaths", paths))
		}
		return d.With("revision", d.Count("revision")+1).
			With("computer.generation", d.Count("computer.generation")+1).
			With("computer.workspaces", folders), nil
	}})
	if longer.Status != settingscap.Done {
		t.Fatal(longer.Status, longer.Code)
	}
	if state := c.next(); state.Served != "none" || c.readable() {
		t.Fatal("served", state.Served)
	}
	if opened := c.owner.Publish(ctx, settingscap.Left{}); opened.Status != settingscap.Done {
		t.Fatal(opened.Status, opened.Code)
	}
	if got := c.exclude("fewer", secondFolder, inside(roots[secondFolder], 15)); got.Status != "done" {
		t.Fatalf("%+v", got)
	}
	if state := c.next(); !c.served(state) || !c.readable() {
		t.Fatal("not served again", state.Served)
	}
}

// verify is the window checking one folder.
func (c *composed) verify(operation, id string) wire.ComputerAuthorityChanged {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.verify-workspace","workspaceId":"` + id + `"}`,
		"verify": map[string]any{"workspaceId": id}})
	must(c.t, err)
	outcome, err := c.change["computer.authority.change"].Handle(context.Background(),
		envelope.Request{
			OperationID: operation,
			Body:        body,
		})
	must(c.t, err)
	var changed wire.ComputerAuthorityChanged
	must(c.t, json.Unmarshal(outcome.Data, &changed))
	return changed
}

// An older profile holds as many folders as are served and one more without its
// identity, which is not served. Checking that one would bind it.
func TestAFolderWithoutIdentityIsNotBoundPastTheLimit(t *testing.T) {
	ctx := context.Background()
	c, base := full(t)
	root, _ := another(t, base, 33)
	const extra = "00000000-0000-4000-8000-000000000999"
	older := c.owner.Change(ctx, request.Change{Edit: func(d *document.Object) (*document.Object, error) {
		f, err := document.Decode([]byte(`{"workspaceId":"` + extra + `","root":"` + root + `","label":"More","access":"read","excludedPaths":[]}`))
		if err != nil {
			return nil, err
		}
		return d.With("revision", d.Count("revision")+1).
			With("computer.generation", d.Count("computer.generation")+1).
			With("computer.workspaces", append(append([]any{}, d.List("computer.workspaces")...), f)), nil
	}})
	if older.Status != settingscap.Done {
		t.Fatal(older.Status, older.Code)
	}
	if opened := c.owner.Publish(ctx, settingscap.Left{}); opened.Status != settingscap.Done || opened.Served.Kind != "granted" {
		t.Fatal(opened.Status, opened.Code, opened.Served.Kind)
	}
	got := c.verify("check-the-extra-one", extra)
	if got.Status != "refused" || got.Code == nil || *got.Code != "WORKSPACE_LIMIT_REACHED" {
		t.Fatalf("%s %v", got.Status, got.Code)
	}
	if state := c.next(); !c.served(state) || !c.readable() {
		t.Fatal("the refused check took something away", state.Served)
	}
}
