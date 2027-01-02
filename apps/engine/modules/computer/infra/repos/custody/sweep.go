package custody

import (
	"errors"
	"io/fs"
)

// SweepCredentials removes what a Store that never ended left of its key: regular files of
// this user under exactly its names. A link is not followed and not removed. The
// caller is the only writer of the folder. An error says that a copy may be left
// and names neither the path nor the key.
func (f *Repo) SweepCredentials() error {
	err := f.sweep()
	var at *fs.PathError
	if errors.As(err, &at) {
		return at.Err
	}
	return err
}
