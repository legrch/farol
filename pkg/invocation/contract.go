package invocation

import (
	"encoding/json"
	"strings"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// member is one field of a shape of the wire.
type member struct {
	Type     string `json:"type"`
	Optional bool   `json:"optional"`
}

type shape struct {
	Fields map[string]member `json:"fields"`
}

var shapes = func() map[string]shape {
	var schema struct {
		Definitions map[string]shape `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(wire.Schema), &schema); err != nil {
		panic(err)
	}
	return schema.Definitions
}()

// kinds are the scalars of a contract that are spelled as a scalar of the wire:
// protobuf JSON writes a 64-bit number as a string. Raw JSON and a nullable ID
// have none.
var kinds = map[string][]protoreflect.Kind{
	"boolean": {protoreflect.BoolKind},
	"int32":   {protoreflect.Int32Kind},
	"uint32":  {protoreflect.Uint32Kind},
	"decimal": {protoreflect.Uint64Kind, protoreflect.StringKind},
	"id":      {protoreflect.StringKind},
	"string":  {protoreflect.StringKind},
	"text":    {protoreflect.StringKind, protoreflect.Int64Kind},
	"utc":     {protoreflect.StringKind},
}

// fits tells whether message is spelled as the named shape: it has the same
// members, each of the same type and absent only where the wire lets it be. The
// limits of a member stay with wire.Validate.
func fits(message protoreflect.MessageDescriptor, name string) bool {
	want, known := shapes[name]
	fields := message.Fields()
	if !known || fields.Len() != len(want.Fields) {
		return false
	}
	for i := range fields.Len() {
		field := fields.Get(i)
		m, named := want.Fields[field.JSONName()]
		if !named || !fitsMember(field, m) {
			return false
		}
	}
	return true
}

func fitsMember(field protoreflect.FieldDescriptor, m member) bool {
	element, list := strings.CutSuffix(m.Type, "[]")
	if list != field.IsList() || field.IsMap() {
		return false
	}
	// A contract cannot promise a message, so one that the wire needs is only
	// missed by wire.Validate.
	nested := field.Kind() == protoreflect.MessageKind
	if m.Optional != field.HasPresence() && (m.Optional || !nested) {
		return false
	}
	if nested {
		return fits(field.Message(), element)
	}
	for _, kind := range kinds[element] {
		if kind == field.Kind() {
			return true
		}
	}
	return false
}
