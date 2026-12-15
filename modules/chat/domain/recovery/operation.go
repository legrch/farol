package recovery

import (
	"encoding/hex"
	"strings"
)

// OperationID reports whether id is a canonical lowercase hyphenated UUID, the
// spelling of a prepared recovery's handoff identifier.
func OperationID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(id, "-", "")
	decoded, err := hex.DecodeString(compact)
	return err == nil && len(decoded) == 16 && hex.EncodeToString(decoded) == compact
}
