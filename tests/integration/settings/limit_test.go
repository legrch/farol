//go:build darwin || linux

// The thirty-third folder, over the composed core of recovery_test.go.
package settings_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
	folderroute "github.com/legrch/farol/modules/computer/desktop/folder"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/modules/computer/domain/settings"
	folderrepo "github.com/legrch/farol/modules/computer/infra/repos/folder"
	transport "github.com/legrch/farol/transport/desktop"
)

// another is a new folder of this test as the picker measures it.
func another(t *testing.T, base string, n int) (string, authority.RootIdentity) {
	t.Helper()
	root := filepath.Join(base, fmt.Sprint("folder", n))
	must(t, os.Mkdir(root, 0o700))
	identity, err := folderrepo.Roots{}.Identity(root)
	must(t, err)
	return root, identity
}

// add is the window adding a picked folder.
func (c *composed) add(operation, root string, identity authority.RootIdentity) wire.ComputerAuthorityChanged {
	c.t.Helper()
	body, err := json.Marshal(map[string]any{"command": `{"kind":"computer.add-workspace","access":"read"}`,
		"add": map[string]any{"access": "read", "picked": map[string]any{"answer": "chosen", "root": root, "label": "More",
			"identity": map[string]any{"device": identity.Device, "inode": identity.Inode}}}})
	must(c.t, err)
	outcome, err := c.change.Methods()["computer.authority.change"].Handle(context.Background(),
		transport.Request{OperationID: operation, Body: body})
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
		added := folderroute.Records{Settings: c.owner}.Add(context.Background(), settings.AddCommand{
			WorkspaceID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+100), Root: root, Label: "More", Home: "/nonexistent-home",
			Access: authority.ReadAccess, RootIdentity: &identity})
		if added.Status != capability.RecordDone {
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
	if got.Status != "refused" || got.Code == nil || *got.Code != "SETTINGS_INPUT_INVALID" {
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
	longer := answered(c.owner.Change(ctx, service.ChangeCommand{Edit: func(d *document.Object) (*document.Object, error) {
		folder, err := document.Decode([]byte(`{"workspaceId":"` + extra + `","root":"` + root + `","label":"More","access":"read",` +
			`"excludedPaths":[],"rootIdentity":{"device":"` + identity.Device + `","inode":"` + identity.Inode + `"}}`))
		if err != nil {
			return nil, err
		}
		return d.With("revision", d.Count("revision")+1).
			With("computer.generation", d.Count("computer.generation")+1).
			With("computer.workspaces", append(d.List("computer.workspaces"), folder)), nil
	}}))
	if longer.Status != service.Done || c.folderCount() != 33 {
		t.Fatal(longer.Status, longer.Code, c.folderCount())
	}
	if state := c.next(); state.Served != "none" || c.readable() {
		t.Fatal("served", state.Served)
	}
	if opened := answered(c.owner.Publish(ctx, service.PublishCommand{})); opened.Status != service.Done {
		t.Fatal(opened.Status, opened.Code)
	}
	removed := answered(c.owner.Change(ctx, service.ChangeCommand{Rule: settings.Ruled(func(s settings.State) (settings.Delta, error) {
		return settings.Remove(s, extra)
	})}))
	if removed.Status != service.Done {
		t.Fatal(removed.Status, removed.Code)
	}
	if state := c.next(); !c.served(state) || !c.readable() {
		t.Fatal("not served again", state.Served)
	}
}
