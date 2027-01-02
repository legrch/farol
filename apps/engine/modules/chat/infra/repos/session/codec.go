// Package session holds the records of the private context store as
// TypeScript writes them: their schemas, digests, directory layout, bounded
// read and atomic write. It does not combine records; nothing here decides
// whether a write may happen.
package session

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Code is why a record was not read or not accepted.
type Code string

func (c Code) Error() string {
	return string(c)
}

// The bounds of record fields, in code points.
const (
	identityLimit = 160
	cursorLimit   = 512
)

// line is one record as stored. It makes none that reads back differently or
// is refused: the whole record, its wrappers counted in its nesting, is the
// ordered representation the reader yields.
func line(prefix, kind string, rest ...codec.Member) ([]byte, error) {
	record := append(codec.Object{{
		Name:  "schemaVersion",
		Value: 1.0,
	}, {
		Name:  "kind",
		Value: kind,
	}}, rest...)
	if !session.Representable(record) {
		return nil, Code(prefix + "_INVALID")
	}
	return append(session.Encode(record), '\n'), nil
}

func body(prefix, kind, name string, value any) ([]byte, error) {
	return line(prefix, kind, codec.Member{
		Name:  name,
		Value: value,
	})
}

// fault tells a later schema from damage.
func fault(value any, prefix string) error {
	object, _ := value.(codec.Object)
	for _, member := range object {
		if member.Name == "schemaVersion" && member.Value != 1.0 {
			return Code(prefix + "_UNSUPPORTED")
		}
	}
	return Code(prefix + "_CORRUPT")
}

// wrapped returns the named members of a record of the given kind.
func wrapped(value any, kind string, names ...string) (map[string]any, bool) {
	fields, ok := session.Fields(value, append([]string{"schemaVersion", "kind"}, names...)...)
	return fields, ok && fields["schemaVersion"] == 1.0 && fields["kind"] == kind
}
