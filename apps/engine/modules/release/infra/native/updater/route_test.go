package updater

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
)

// The journal binding is the pinned operation directory beneath the update
// directory; without a borrowed operation directory there is none.
func TestFilesBindingIsThePinnedOperationDirectory(t *testing.T) {
	if _, ok := (Files{}).Binding(); ok {
		t.Fatal("a binding without an operation directory")
	}
	operation, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Close()
	f := Files{Routes: route.Files{
		Operation:         operation,
		OperationIdentity: route.Identity{Device: "1", Inode: "2"},
		UpdateIdentity:    route.Identity{Device: "3", Inode: "4"},
	}}
	binding, ok := f.Binding()
	if !ok || binding != (release.JournalDirectory{Device: "1", Inode: "2", ParentDevice: "3", ParentInode: "4"}) {
		t.Fatal(binding, ok)
	}
}

// Log writes under the borrowed operation directory only, and a route set
// without one logs nothing.
func TestFilesLogWritesUnderTheOperationDirectory(t *testing.T) {
	Files{}.Log("starting", "") // Must not panic.
	dir, operation := helperLogDirectory(t)
	Files{Routes: route.Files{Operation: operation}}.Log("starting", "")
	requireHelperLog(t, dir, "starting:")
	if entries, _ := os.ReadDir(dir); len(entries) != 1 || entries[0].Name() != filepath.Base("helper.log.jsonl") {
		t.Fatal("log leaf", entries)
	}
}

type foreignFiles struct{}

func (foreignFiles) Binding() (release.JournalDirectory, bool) {
	return release.JournalDirectory{}, false
}
func (foreignFiles) Log(string, string) {}

// Only this package's own route sets are readable here.
func TestFilesRefusesAForeignRouteSet(t *testing.T) {
	for _, f := range []client.UpdaterFiles{nil, foreignFiles{}, &Files{}} {
		if _, err := files(f); err == nil || !strings.Contains(err.Error(), "release_closed_helper_refused_or_unknown") {
			t.Fatalf("%T accepted", f)
		}
	}
	if _, err := files(Files{}); err != nil {
		t.Fatal(err)
	}
}
