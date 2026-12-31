package custody

import (
	"io"
	"os"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Digest identifies the saved key; it is false where none is saved. A file
// longer than any key is unsafe and is not read to its end.
func (f *Repo) Digest() (string, bool, error) {
	stored, err := f.Stored()
	if err != nil || !stored {
		return "", false, err
	}
	file, err := os.OpenFile(f.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, connector.MaxSecretBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(raw) > connector.MaxSecretBytes {
		return "", false, errUnsafe
	}
	return connector.NewSecret(string(raw)).Digest(), true, nil
}
