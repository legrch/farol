package custody

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	custodyrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/custody"
)

func (f *fake) Reference() (string, error) {
	if f.statusErr != nil {
		return "", f.statusErr
	}
	return "file:/keys/control-plane-api-key", nil
}

func TestReferenceNamesTheSavedKeyAlone(t *testing.T) {
	ctx := context.Background()
	s, f := composed(t)
	f.stored = false
	reference, stored, err := s.Reference(ctx)
	if err != nil || stored || reference != "" {
		t.Fatal(reference, stored, err)
	}
	f.stored, f.sweepErr = true, errors.New("busy")
	reference, stored, err = s.Reference(ctx)
	if err != nil || !stored || reference != "file:/keys/control-plane-api-key" {
		t.Fatal(reference, stored, err)
	}
	f.statusErr = errors.New("unsafe")
	reference, stored, err = s.Reference(ctx)
	if !errors.Is(err, f.statusErr) || stored {
		t.Fatal(reference, stored, err)
	}
	if f.swept != 3 {
		t.Fatal("the copies of a store that died were looked for", f.swept)
	}
}

func TestKeysNameTheKeyFileOfItsOwner(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "keys")
	file, err := custodyrepo.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	keys := New(Deps{Keys: file})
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

// A launch with no state directory has no owner: a start hears the store's
// failure and nothing panics.
func TestAMissingOwnerNamesNoKey(t *testing.T) {
	var none *Capability
	reference, stored, err := none.Reference(context.Background())
	if !errors.Is(err, errKeys) || stored || reference != "" {
		t.Fatal(reference, stored, err)
	}
}
