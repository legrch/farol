package probe

import (
	"regexp"
	"slices"
	"strings"
)

// The generated schema is read as untyped JSON: only the few shapes that Farol
// sends and reads are asked of it, and everything else may differ.

// missing is what a path leads to where there is nothing, which is not null.
type missing struct{}

func record(value any) map[string]any {
	object, _ := value.(map[string]any)
	return object
}

func list(value any) []any {
	items, _ := value.([]any)
	return items
}

func child(value any, keys ...string) any {
	for _, key := range keys {
		next, present := record(value)[key]
		if !present {
			return missing{}
		}
		value = next
	}
	return value
}

func present(value any) bool {
	return value != any(missing{})
}

func includes(value any, text string) bool {
	return slices.Contains(list(value), any(text))
}

func required(schema any, names ...string) bool {
	for _, name := range names {
		if !includes(child(schema, "required"), name) {
			return false
		}
	}
	return true
}

// ofType finds the variant of a union whose type names it.
func ofType(variants any, name string, holds func(any) bool) bool {
	return slices.ContainsFunc(list(variants), func(variant any) bool {
		return includes(child(variant, "properties", "type", "enum"), name) && holds(variant)
	})
}

const definitions = "#/definitions/"

// shaped reports a schema of one written shape: "ref:Name", "nullable-ref:Name",
// "array:Name", or the exact set of its types, as "string|null".
func shaped(schema any, shape string) bool {
	object := record(schema)
	if object == nil {
		return false
	}
	names := func(part any, key, value string) bool { return child(part, key) == any(value) }
	if name, is := strings.CutPrefix(shape, "ref:"); is {
		return names(object, "$ref", definitions+name) ||
			slices.ContainsFunc(list(object["allOf"]), func(part any) bool { return names(part, "$ref", definitions+name) })
	}
	if name, is := strings.CutPrefix(shape, "nullable-ref:"); is {
		parts := list(object["anyOf"])
		return slices.ContainsFunc(parts, func(part any) bool { return names(part, "$ref", definitions+name) }) &&
			slices.ContainsFunc(parts, func(part any) bool { return names(part, "type", "null") })
	}
	if name, is := strings.CutPrefix(shape, "array:"); is {
		return object["type"] == any("array") && child(object, "items", "$ref") == any(definitions+name)
	}
	expected, actual := strings.Split(shape, "|"), list(object["type"])
	if one, is := object["type"].(string); is {
		actual = []any{one}
	}
	return len(expected) == len(actual) && !slices.ContainsFunc(expected, func(name string) bool { return !slices.Contains(actual, any(name)) })
}

// admits reports a text schema, or a union of them, that takes every value.
func admits(schema any, values ...string) bool {
	object := record(schema)
	if object == nil {
		return false
	}
	candidates := []any{schema}
	if union, is := object["oneOf"]; is && union != nil {
		candidates = list(union)
	}
	for _, value := range values {
		if !slices.ContainsFunc(candidates, func(candidate any) bool {
			return child(candidate, "type") == any("string") && includes(child(candidate, "enum"), value)
		}) {
			return false
		}
	}
	return true
}

var definition = regexp.MustCompile(`^#/definitions/([A-Za-z0-9_]+)$`)

// referred is the definition that a reference names, empty for any other.
func referred(reference any) string {
	text, _ := reference.(string)
	if match := definition.FindStringSubmatch(text); match != nil {
		return match[1]
	}
	return ""
}
