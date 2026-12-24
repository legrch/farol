package admission

import (
	"encoding/json"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

const (
	suffix = ".json"
	// maximum bounds an existing record; a longer file is not read as one.
	maximum = 256
)

// named reports whether an entry of the directory carries a record name.
func named(entry string) bool {
	key, found := strings.CutSuffix(entry, suffix)
	return found && digest.Valid(key)
}

// encode is the whole file, without a newline. The intent is a checked digest,
// so it needs no escaping.
func encode(intent string) []byte {
	return []byte(`{"schema":1,"intentSha256":"` + intent + `"}`)
}

// classify reads an existing record as leniently as the TypeScript provider
// does: any JSON object whose schema is the number 1 and whose intentSha256 is a
// string. The map keeps the keys case sensitive, which a struct would not, and
// takes the last of repeated ones, as JSON.parse does.
func classify(content []byte, intent string) repo.TurnAdmission {
	var fields map[string]json.RawMessage
	var schema, stored any
	if json.Unmarshal(content, &fields) != nil ||
		json.Unmarshal(fields["schema"], &schema) != nil ||
		json.Unmarshal(fields["intentSha256"], &stored) != nil {
		return repo.TurnUnknown
	}
	text, isText := stored.(string)
	switch {
	case schema != float64(1) || !isText:
		return repo.TurnUnknown
	case text == intent:
		return repo.TurnReplayed
	default:
		return repo.TurnConflict
	}
}
