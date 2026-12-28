package custody_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	custody "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	repo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
)

func TestKeysNameTheKeyFileOfItsOwner(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "keys")
	file, err := repo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	keys := custody.Keys{Custody: custody.New(custody.Dependencies{Keys: file})}
	if reference, stored, err := keys.Reference(ctx); err != nil || stored || reference != "" {
		t.Fatal(reference, stored, err)
	}
	const key = "fixture-runtime-key-000000000000"
	if err := file.Store(connector.NewSecret(key)); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(root, "control-plane-api-key")
	died := filepath.Join(root, ".control-plane-api-key.0f8fad5b-d9cb-469f-a165-70867728950e.tmp")
	if err := os.WriteFile(died, []byte(key), 0o600); err != nil {
		t.Fatal(err)
	}
	// The spelling the tunnel client was given by the desktop.
	if reference, stored, err := keys.Reference(ctx); err != nil || !stored || reference != "file:"+saved {
		t.Fatal(reference, stored, err)
	}
	if _, err := os.Lstat(died); !os.IsNotExist(err) {
		t.Fatal("a copy of the key outlived a start", err)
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
