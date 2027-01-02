package settings

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func folder(t *testing.T) (string, *Repo, *document.Object) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "state")
	file, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	first, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	return root, file, first
}

func saved(t *testing.T, root string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestAConfirmationAndAnInterruptedCheckSurviveReopening(t *testing.T) {
	root, file, first := folder(t)
	const proof = `{"tunnelId":"tunnel_fixture","connectorGeneration":2,"confirmedAt":"2026-12-20T10:00:00.000Z"}`
	value, err := document.Decode([]byte(proof))
	if err != nil {
		t.Fatal(err)
	}
	const key = "connectors.secureMcp."
	current := first.With(key+"generation", 2.0).With(key+"tunnelId", "tunnel_fixture").
		With(key+"credential", "stored").With(key+"confirmed", value).
		With("setup.verify.outcomeUnknown", true)
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: current,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	before := saved(t, root)
	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := reopened.LoadDocument()
	if err != nil || loaded == nil {
		t.Fatal(err)
	}
	if !loaded.Flag("setup.verify.outcomeUnknown") || string(document.Compact(loaded.At(key+"confirmed"))) != proof {
		t.Fatal("lost the interrupted check or the connector confirmation")
	}
	if _, err := reopened.SaveDocument(repoport.SaveDocumentParams{
		Document: loaded,
		Fence:    repoport.DocumentFence{},
	}); err != nil || saved(t, root) != before {
		t.Fatal("the saved settings changed on restart", err)
	}
}

func TestARefusedFenceWritesNothing(t *testing.T) {
	root, file, first := folder(t)
	if _, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
	stop := errors.New("STOP")
	refuse := func() error { return stop }
	for _, fence := range []repoport.DocumentFence{{BeforeWrite: refuse}, {BeforePublication: refuse}} {
		attempted, err := file.SaveDocument(repoport.SaveDocumentParams{
			Document: first.With("revision", uint64(2)),
			Fence:    fence,
		})
		if attempted || !errors.Is(err, stop) || saved(t, root) != string(document.File(first)) {
			t.Fatal(attempted, err)
		}
	}
	if attempted, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first.With("extra", 1.0),
		Fence:    repoport.DocumentFence{},
	}); attempted || err == nil {
		t.Fatal("another shape was written")
	}
	large := first.With("tasks", strings.Repeat("x", maximum))
	if attempted, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: large,
		Fence:    repoport.DocumentFence{},
	}); attempted || !errors.Is(err, domain.ErrSettingsTooLarge) {
		t.Fatal(err)
	}
	file.FenceDocument()
	if attempted, err := file.SaveDocument(repoport.SaveDocumentParams{
		Document: first,
		Fence:    repoport.DocumentFence{},
	}); attempted || !errors.Is(err, domain.ErrSettingsWriteUnknown) {
		t.Fatal(err)
	}
}
