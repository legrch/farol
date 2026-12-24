// Package resume keeps the mark that keeps Farol's own starts off as one empty
// file in the launch root, apart from the settings whose write it stands for.
package resume

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/legrch/farol/modules/computer/app/ports/repo"
)

const name = "resume-held"

// Marker holds only the path: nothing is touched until a method asks.
type Marker struct{ root string }

var _ repo.ResumeMarker = (*Marker)(nil)

// New takes the launch root.
func New(root string) *Marker { return &Marker{root: root} }

func (f *Marker) path() string { return filepath.Join(f.root, name) }

// Hold creates the file and makes its name durable.
func (f *Marker) Hold() error {
	if err := os.MkdirAll(f.root, 0o700); err != nil {
		return err
	}
	// O_EXCL refuses a link in the file's place as it refuses a file.
	file, err := os.OpenFile(f.path(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return err
	}
	directory, err := os.Open(f.root)
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

// Held answers whether anything has the mark's name.
func (f *Marker) Held() (bool, error) {
	_, err := os.Lstat(f.path())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (f *Marker) Release() error {
	if err := os.Remove(f.path()); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
