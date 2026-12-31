package journal

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The digests an original stop binds. Each is SHA-256 over the text
// JSON.stringify wrote for it, which document.Compact writes again, so a journal
// one writer started is finished by the other. The command is taken as the
// desktop parsed it, its members in the order it holds them.

// CommandDigest identifies the owner's command.
func CommandDigest(command *document.Object) string {
	return hashed(document.Compact(command))
}

// RequestDigest binds the command to the revision and generations of the
// settings it was admitted over.
func RequestDigest(command *document.Object, revision, computer, connector uint64) string {
	return hashed(document.Compact(document.New(
		document.Pair{Key: "command", Value: command},
		document.Pair{Key: "revision", Value: float64(revision)},
		document.Pair{Key: "computerGeneration", Value: float64(computer)},
		document.Pair{Key: "connectorGeneration", Value: float64(connector)},
	)))
}

func hashed(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}
