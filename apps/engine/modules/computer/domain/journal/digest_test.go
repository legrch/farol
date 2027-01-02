package journal

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The bytes are JSON.stringify's: what JSON must escape is escaped, and nothing
// else is, U+2028 and <>& included.
func TestDigestsHashTheDesktopText(t *testing.T) {
	command := document.New(
		document.Pair{
			Key:   "kind",
			Value: "computer.rename",
		},
		document.Pair{
			Key:   "name",
			Value: "a \"b\" <c>&\u2028\n\x01 ж 😀",
		},
	)
	sum := func(text string) string {
		s := sha256.Sum256([]byte(text))
		return hex.EncodeToString(s[:])
	}
	text := "{\"kind\":\"computer.rename\",\"name\":\"a \\\"b\\\" <c>&\u2028\\n\\u0001 ж 😀\"}"
	if got := CommandDigest(command); got != sum(text) {
		t.Fatal("command", got)
	}
	want := sum(`{"command":` + text + `,"revision":12,"computerGeneration":3,"connectorGeneration":2}`)
	if got := RequestDigest(command, 12, 3, 2); got != want {
		t.Fatal("request", got)
	}
}
