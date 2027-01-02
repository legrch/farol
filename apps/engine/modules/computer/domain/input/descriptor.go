package input

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// Descriptor is the JSON Schema that is published for the arguments of a tool.
func (s Schema) Descriptor() *document.Object {
	return s.describe(document.Pair{
		Key:   "$schema",
		Value: "https://json-schema.org/draft/2020-12/schema",
	})
}

func (s Schema) describe(head ...document.Pair) *document.Object {
	if s.Nullable {
		s.Nullable = false
		return document.New(document.Pair{
			Key: "anyOf",
			Value: []any{
				s.describe(), document.New(document.Pair{
					Key:   "type",
					Value: "null",
				}),
			},
		})
	}
	var pairs []document.Pair
	add := func(key string, value any) {
		pairs = append(pairs, document.Pair{
			Key:   key,
			Value: value,
		})
	}
	bound := func(least, most string) {
		if s.Least != nil {
			add(least, float64(*s.Least))
		}
		if s.Most != nil {
			add(most, float64(*s.Most))
		}
	}
	switch s.Kind {
	case List:
		bound("minItems", "maxItems")
		add("type", string(List))
		add("items", s.Items.describe())
	case Count:
		add("type", "integer")
		bound("minimum", "maximum")
	case Object:
		add("type", string(Object))
		pairs = append(pairs, head...)
		var fields []document.Pair
		var required []any
		for _, field := range s.Fields {
			fields = append(fields, document.Pair{
				Key:   field.Name,
				Value: field.describe(),
			})
			if !field.Optional {
				required = append(required, field.Name)
			}
		}
		add("properties", document.New(fields...))
		if len(required) > 0 {
			add("required", required)
		}
		add("additionalProperties", false)
	default:
		add("type", string(s.Kind))
		bound("minLength", "maxLength")
		if s.Literal != "" {
			add("const", s.Literal)
		}
		if s.Format != "" {
			add("format", s.Format)
		}
		if s.Pattern != "" {
			add("pattern", s.Pattern)
		}
	}
	return document.New(pairs...)
}
