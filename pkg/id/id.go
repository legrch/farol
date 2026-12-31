// Package id makes the random identities the engine names things with.
package id

import (
	"crypto/rand"
	"fmt"
)

// Random makes random UUIDs, as the desktop app's randomUUID does.
type Random struct{}

func (Random) New() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6], id[8] = id[6]&0x0F|0x40, id[8]&0x3F|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), nil
}
