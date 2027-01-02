//go:build darwin || linux

package engine

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// One folder is approved, published and inspected. The tools give its approved
// files and refuse an excluded one, a symlink that leaves the root and a folder
// the owner never approved.
func TestAnApprovedFolderGivesOnlyItsApprovedFiles(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	const notes, secret, outside, second = "engine notes\nfind the needle here\n", "needle of an excluded file\n", "needle outside the root\n", "needle of a second folder\n"
	fx.write(t, "workspace/notes.md", notes)
	fx.write(t, "workspace/docs/guide.md", "guide\n")
	fx.write(t, "workspace/private/token.txt", secret)
	target := fx.write(t, "outside/plain.txt", outside)
	other := filepath.Dir(fx.write(t, "second/other.txt", second))
	must(t, os.Symlink(target, filepath.Join(fx.workspace, "leak.txt")))
	must(t, os.Symlink(other, filepath.Join(fx.workspace, "linked")))

	e := fx.start(t)
	publication := e.approve(fx.workspace, "read", "private")

	// The owner inspects what was approved, through the desktop's own pipe.
	listing := data[wire.ComputerSettingsListResponse](t, "ComputerSettingsListResponse",
		e.ok("computer.settings.list", wire.ComputerSettingsListRequest{
			Publication:  publication,
			WorkspaceId:  fx.folder,
			RelativePath: ".",
		}, ""))
	if listing.Root.Path != fx.workspace || !strings.Contains(string(listing.Entries), `"notes.md"`) {
		t.Fatalf("owner listing: %+v %s", listing.Root, listing.Entries)
	}

	c := e.connect()
	c.discover()
	list := data[wire.ComputerListResponse](t, "ComputerListResponse",
		c.ok("computer.workspace.list", c.target(map[string]any{
			"workspaceId":  fx.folder,
			"relativePath": ".",
		}), ""))
	entries := string(list.Entries)
	for _, name := range []string{`"notes.md"`, `"docs/"`} {
		if !strings.Contains(entries, name) {
			t.Fatalf("the listing lacks %s: %s", name, entries)
		}
	}
	if strings.Contains(entries, "private") {
		t.Fatalf("the listing names an excluded folder: %s", entries)
	}
	if got := c.read("notes.md"); got.Text != notes {
		t.Fatalf("read: %q", got.Text)
	}
	search := c.ok("computer.workspace.search", c.target(map[string]any{
		"workspaceId":  fx.folder,
		"relativePath": ".",
		"pattern":      "needle",
	}), "")
	found := data[wire.ComputerSearchResponse](t, "ComputerSearchResponse", search)
	if matched := string(found.Matches); !strings.Contains(matched, "notes.md") {
		t.Fatalf("search: %s", search.Data)
	}
	for _, hidden := range []string{"excluded", "outside the root", "second folder", "token.txt", "leak.txt", "other.txt"} {
		if strings.Contains(string(search.Data), hidden) {
			t.Fatalf("search disclosed %q: %s", hidden, search.Data)
		}
	}

	reads := []string{"private/token.txt", "leak.txt", "linked/other.txt", "../second/other.txt", "../outside/plain.txt"}
	codes := []string{}
	for _, relative := range reads {
		codes = append(codes, c.refused("computer.workspace.read", c.target(map[string]any{
			"workspaceId":  fx.folder,
			"relativePath": relative,
		}), ""))
	}
	codes = append(codes,
		c.refused("computer.workspace.list", c.target(map[string]any{
			"workspaceId":  fx.folder,
			"relativePath": "linked",
		}), ""),
		c.refused("computer.workspace.list", c.target(map[string]any{
			"workspaceId":  fx.folder,
			"relativePath": "private",
		}), ""),
		// A second folder is no workspace of this execution.
		c.refused("computer.workspace.read", c.target(map[string]any{
			"workspaceId":  "00000000-0000-4000-8000-0000000000a2",
			"relativePath": "other.txt",
		}), ""))
	if slices.Contains(codes, "") {
		t.Fatalf("a refusal without a code: %q", codes)
	}
	t.Logf("refusals: %q", codes)
	// The reads that follow the refusals are still served.
	if got := c.read("docs/guide.md"); got.Text != "guide\n" {
		t.Fatalf("read after the refusals: %q", got.Text)
	}
	e.close(c, "close-folder")
	e.stop(t)
	fx.absent(t, "engine notes", "find the needle", base64.StdEncoding.EncodeToString([]byte(notes)))
}

// The owner takes away the folder that a connector reads. The change tells the
// MCP process to leave, which it does, and from then on its socket gives nothing
// of the folder; the client ends and the change is made. What was published for
// the folder shows the owner nothing more either.
func TestAFolderTakenAwayIsReadByNoConnector(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/status.txt", before)
	e := fx.start(t)
	publication := e.approve(fx.workspace, "read")
	c := e.connect()
	c.discover()
	if got := c.read("status.txt"); got.Text != before {
		t.Fatalf("read: %q", got.Text)
	}
	listing := wire.ComputerSettingsListRequest{
		Publication:  publication,
		WorkspaceId:  fx.folder,
		RelativePath: ".",
	}
	e.ok("computer.settings.list", listing, "")

	watching := c.start("computer.member.observe", wire.Empty{}, "")
	taking := e.start("computer.authority.change", fx.takeAway(), "take-away")
	if seen := c.outcome(watching); seen.Status != "ok" {
		t.Fatalf("the MCP process's watch: %s %s", seen.Status, value(seen.Code))
	}
	c.ok("computer.member.leave", wire.ComputerMemberLeave{}, "")
	c.refused("computer.workspace.read", c.target(map[string]any{
		"workspaceId":  fx.folder,
		"relativePath": "status.txt",
	}), "")
	made := e.changed(e.outcome(taking))
	if made.Status != "done" || !made.Stopped || made.State.Publication == nil || *made.State.Publication == publication {
		t.Fatalf("the change: %s %s, stopped %t, %+v", made.Status, value(made.Code), made.Stopped, made.State.Publication)
	}
	gone(t, fx.runs(t)[0])
	e.refused("computer.settings.list", listing, "")
	e.end(t)
}
