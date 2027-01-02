package custody

import (
	"io"
	"os"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// DigestCredential identifies the saved key; it is nil where none is saved. A file
// longer than any key is unsafe and is not read to its end.
func (f *Repo) DigestCredential() (*string, error) {
	stored, err := f.HasCredential()
	if err != nil || !stored {
		return nil, err
	}
	file, err := os.OpenFile(f.path(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, connector.MaxSecretBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > connector.MaxSecretBytes {
		return nil, errUnsafe
	}
	value := connector.NewSecret(string(raw)).Digest()
	return &value, nil
}
