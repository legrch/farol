package invocation

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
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

// embeds names the shapes that hold raw JSON, in a member of their own or in one
// of a nested shape.
var embeds = func() map[string]bool {
	found := map[string]bool{"json": true}
	for grown := true; grown; {
		grown = false
		for name, s := range shapes {
			for _, m := range s.Fields {
				if element, _ := strings.CutSuffix(m.Type, "[]"); found[element] && !found[name] {
					found[name], grown = true, true
				}
			}
		}
	}
	return found
}()

// kinds are the scalars of a contract that are spelled as a scalar of the wire:
// protobuf JSON writes a 64-bit number as a string. Raw JSON is bytes in a
// contract. A nullable ID has none.
var kinds = map[string][]protoreflect.Kind{
	"boolean": {protoreflect.BoolKind},
	"int32":   {protoreflect.Int32Kind},
	"uint32":  {protoreflect.Uint32Kind},
	"decimal": {protoreflect.Uint64Kind, protoreflect.StringKind},
	"id":      {protoreflect.StringKind},
	"string":  {protoreflect.StringKind},
	"text":    {protoreflect.StringKind, protoreflect.Int64Kind},
	"utc":     {protoreflect.StringKind},
	"json":    {protoreflect.BytesKind},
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
	// A contract cannot promise a message, so one that the wire needs is only
	// missed by wire.Validate.
	nested := field.Kind() == protoreflect.MessageKind
	if m.Optional != field.HasPresence() && (m.Optional || !nested) {
		return false
	}
	return sameType(field, m, fits)
}

// takes tells whether message has a field of the same type for every member of
// the named shape. A request may leave a member out where the wire lets it, and
// the method then finds the field empty.
func takes(message protoreflect.MessageDescriptor, name string) bool {
	want, known := shapes[name]
	for named, m := range want.Fields {
		field := message.Fields().ByJSONName(named)
		if field == nil || !sameType(field, m, takes) {
			return false
		}
		// An answer spells a signed number as a text. A text that is asked with may
		// be any, and is no number.
		if strings.TrimSuffix(m.Type, "[]") == "text" && field.Kind() != protoreflect.StringKind {
			return false
		}
	}
	return known
}

// sameType compares one value or a list of them; nested compares a message.
func sameType(field protoreflect.FieldDescriptor, m member, nested func(protoreflect.MessageDescriptor, string) bool) bool {
	element, list := strings.CutSuffix(m.Type, "[]")
	if list != field.IsList() || field.IsMap() {
		return false
	}
	if field.Kind() == protoreflect.MessageKind {
		return nested(field.Message(), element)
	}
	return slices.Contains(kinds[element], field.Kind())
}

var errNotJSON = errors.New("invocation_answer_not_json")

// carried is the object raw of the named shape as protobuf JSON takes it: raw
// JSON is bytes there, which it writes in base64.
func carried(name string, raw json.RawMessage) (json.RawMessage, error) {
	return rewritten(name, raw, func(value json.RawMessage) (json.RawMessage, error) {
		return json.Marshal([]byte(value))
	})
}

// shown is the object raw that protobuf JSON wrote, as the wire spells the named
// shape.
func shown(name string, raw json.RawMessage) (json.RawMessage, error) {
	return rewritten(name, raw, func(value json.RawMessage) (json.RawMessage, error) {
		var held []byte
		if err := json.Unmarshal(value, &held); err != nil {
			return nil, err
		}
		// Checked here, on its own: inside the object it could pass for more
		// members.
		if !json.Valid(held) {
			return nil, errNotJSON
		}
		return held, nil
	})
}

// rewritten is value, of the type name, with every raw JSON in it changed. The
// members keep their order.
func rewritten(name string, value json.RawMessage, change func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	element, list := strings.CutSuffix(name, "[]")
	switch {
	case !embeds[element]:
		return value, nil
	case list:
		return each(value, '[', ']', func(string) string { return element }, change)
	case element == "json":
		return change(value)
	}
	return each(value, '{', '}', func(key string) string { return shapes[element].Fields[key].Type }, change)
}

// each changes the values of one object or list between open and end; typed is
// the type of the value under a key.
func each(raw json.RawMessage, open, end byte, typed func(string) string, change func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	out := []byte{open}
	for decoder.More() {
		if len(out) > 1 {
			out = append(out, ',')
		}
		key := ""
		if open == '{' {
			token, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, _ = token.(string)
			named, err := json.Marshal(key)
			if err != nil {
				return nil, err
			}
			out = append(append(out, named...), ':')
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		changed, err := rewritten(typed(key), value, change)
		if err != nil {
			return nil, err
		}
		out = append(out, changed...)
	}
	return append(out, end), nil
}
