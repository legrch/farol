//go:build !darwin && !linux

package staging

import (
	"errors"
	"io/fs"
	"os"
)

// Other systems have no private directory to stage in.
var errUnsupported = errors.New("attachment staging is not supported on this system")

func private(string) error {
	return errUnsupported
}

func open(string) (*os.File, error) {
	return nil, errUnsupported
}

func create(string) (*os.File, error) {
	return nil, errUnsupported
}

func owned(fs.FileInfo) bool {
	return false
}

func single(fs.FileInfo) bool {
	return false
}
