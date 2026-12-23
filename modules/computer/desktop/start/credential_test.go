package start

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	custody "github.com/legrch/farol/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	repo "github.com/legrch/farol/modules/computer/infra/repos/custody"
)

func TestKeysNameTheKeyFileOfItsOwner(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "keys")
	file, err := repo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	keys := Keys{Custody: custody.New(custody.Dependencies{Keys: file})}
	if reference, stored, err := keys.Reference(ctx); err != nil || stored || reference != "" {
		t.Fatal(reference, stored, err)
	}
	const key = "fixture-runtime-key-000000000000"
	if err := file.Store(connector.NewSecret(key)); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(root, "control-plane-api-key")
	// The spelling the tunnel client was given by the desktop.
	if reference, stored, err := keys.Reference(ctx); err != nil || !stored || reference != "file:"+saved {
		t.Fatal(reference, stored, err)
	}
	// A key file others can read is refused, not reported as absent.
	if err := os.Chmod(saved, 0o644); err != nil {
		t.Fatal(err)
	}
	reference, stored, err := keys.Reference(ctx)
	if err == nil || stored || reference != "" || strings.Contains(err.Error(), key) {
		t.Fatal(reference, stored, err)
	}
}
