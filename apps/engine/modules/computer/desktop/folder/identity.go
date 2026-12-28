package folder

import (
	"crypto/rand"
	"fmt"
)

// NewID names a pick, a folder or a preview, in the form the settings file and
// the window require of one: a version 4 UUID.
func NewID() string {
	var b [16]byte
	// It never fails: the process ends where no randomness can be read.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
