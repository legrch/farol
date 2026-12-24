// Package durable holds the steps of a private write that are the same for
// every writer: making the new file, giving it its content and making a
// directory's names last. It classifies nothing. Every failure is returned as it
// is, and whether a name may already have been published is the caller's to say.
package durable

import (
	"errors"
	"io"
)

// Write gives file its whole content, has sync make it durable and closes it.
// The file is closed whatever failed, and one that was not written whole is not
// synced. sync is the caller's: file.Sync, or what stands for it.
func Write(file io.WriteCloser, data []byte, sync func() error) error {
	n, err := file.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = sync()
	}
	return errors.Join(err, file.Close())
}
