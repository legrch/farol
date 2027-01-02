package custody

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestTheKeyFileIsPrivateAndNamed(t *testing.T) {
	file, root := open(t)
	if stored, err := file.HasCredential(); err != nil || stored {
		t.Fatal("no key yet", err)
	}
	if digest, err := file.DigestCredential(); err != nil || digest != nil {
		t.Fatal("no digest yet", err)
	}
	if _, err := file.ReferenceCredential(); !errors.Is(err, errMissing) {
		t.Fatal(err)
	}
	for _, key := range []string{first, second} {
		if err := file.SaveCredential(connector.NewSecret(key)); err != nil {
			t.Fatal(err)
		}
		holds(t, root, key)
		digest, err := file.DigestCredential()
		if err != nil || digest == nil || *digest != connector.NewSecret(key).Digest() {
			t.Fatal("the digest is of the saved key", err)
		}
	}
	if mode(t, root) != 0o700 || mode(t, filepath.Join(root, "control-plane-api-key")) != 0o600 {
		t.Fatal("modes")
	}
	if reference, err := file.ReferenceCredential(); err != nil || reference != "file:"+filepath.Join(root, "control-plane-api-key") {
		t.Fatal(reference, err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if stored, err := file.HasCredential(); err != nil || !stored || mode(t, root) != 0o700 {
		t.Fatal("an open folder is closed again", err)
	}
	if _, err := Open("relative"); !errors.Is(err, errRoot) {
		t.Fatal(err)
	}
}
