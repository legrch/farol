package disk

// Which directory entries are records of which kind.

import (
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

// KeyLength is the length of the key that names a record or a task directory.
const KeyLength = 64

// IsKeyed reports a checkpoint, summary or attempt named by its key.
func IsKeyed(name string) bool {
	key, ok := strings.CutSuffix(name, ".json")
	return ok && document.Hexadecimal(key, KeyLength)
}

// Prefixed reports a publication or completion record.
func Prefixed(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	return ok && IsKeyed(rest)
}

// OperationRecord reports any record that can carry an operation id, epoch
// admissions included.
func OperationRecord(name string) bool {
	epoch, ok := strings.CutSuffix(name, ".json")
	return IsKeyed(name) || (ok && epoch != "" && strings.Trim(epoch, "0123456789") == "")
}

// EpochName is the file of the admission of a source epoch.
func EpochName(epoch int64) string {
	return strconv.FormatInt(epoch, 10) + ".json"
}
