// Package id draws the random part of this module's Route B tool call names.
package id

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Random draws 8 random bytes as 16 lowercase hexadecimal characters.
type Random struct{}

var _ client.CallEntropy = Random{}

func (Random) Draw() (string, error) {
	var drawn [8]byte
	if _, err := rand.Read(drawn[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(drawn[:]), nil
}
