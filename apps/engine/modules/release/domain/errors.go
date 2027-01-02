// Package domain holds the error values of the release module.
package domain

import "errors"

var (
	// ErrNotFolder refuses to remove what is not a real folder.
	ErrNotFolder = errors.New("release: not a folder")
	// ErrNotOwned refuses to remove a folder of another account.
	ErrNotOwned = errors.New("release: folder of another account")
	// ErrMoved refuses a folder that was replaced while it was being opened.
	ErrMoved = errors.New("release: folder was replaced")
)
