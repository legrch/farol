//go:build darwin || linux

package policy

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
)

// The inspection asks whichever producer the Computer composes.
func TestProducersDiscoverGitAlike(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(base, "work")
	if err := os.MkdirAll(filepath.Join(work, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	measured := imageFixtureRoot(t, work)
	want := authority.GitMetadata{
		GitDirectory:    filepath.Join(base, "work", ".git"),
		CommonDirectory: filepath.Join(base, "work", ".git"),
	}
	for name, folders := range map[string]clientport.Folders{
		"one policy":    &filesystemclient.Client{},
		"both policies": &Client{},
	} {
		got, err := folders.GitMetadata(context.Background(), clientport.GitMetadataParams{
			Measured:        measured,
			HistoryApproved: true,
		})
		if err != nil || got == nil || *got != want {
			t.Fatal(name, got, err)
		}
	}
}
