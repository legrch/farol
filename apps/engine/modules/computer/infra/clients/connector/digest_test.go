package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// escaped is a text whose JSON spelling is the encoder's own.
const escaped = "a<b>&c\u2028ж\xff"

func text(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func sumOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
