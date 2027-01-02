package session

// Which directory entries are records of which kind.

import (
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session/internal/document"
)

const keyLength = 64

// keyed is a checkpoint, summary or attempt named by its key.
func keyed(name string) bool {
	key, ok := strings.CutSuffix(name, ".json")
	return ok && document.Hexadecimal(key, keyLength)
}

// prefixed is a publication or completion record.
func prefixed(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	return ok && keyed(rest)
}

// operationRecord is any record that can carry an operation id, epoch
// admissions included.
func operationRecord(name string) bool {
	epoch, ok := strings.CutSuffix(name, ".json")
	return keyed(name) || (ok && epoch != "" && strings.Trim(epoch, "0123456789") == "")
}

func epochName(epoch int64) string {
	return strconv.FormatInt(epoch, 10) + ".json"
}
