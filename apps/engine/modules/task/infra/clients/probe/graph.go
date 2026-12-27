package probe

import (
	"maps"
	"reflect"
	"slices"
)

// The most definitions one request may refer to.
const maximumDefinitions = 512

// requests reports that the client schema takes the method with exactly the
// parameters that their own file describes.
func requests(client any, method, params string, standalone any) bool {
	return sameGraph(client, standalone, params) && slices.ContainsFunc(list(child(client, "oneOf")), func(candidate any) bool {
		return child(candidate, "type") == any("object") &&
			includes(child(candidate, "properties", "method", "enum"), method) &&
			child(candidate, "properties", "method", "type") == any("string") &&
			required(candidate, "id", "method", "params") &&
			child(candidate, "properties", "params", "$ref") == any(definitions+params)
	})
}

// references are the definitions a schema names; false for one that names
// anything else.
func references(value any) (found []string, ok bool) {
	pending := []any{value}
	for len(pending) > 0 {
		next := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if items := list(next); items != nil {
			pending = append(pending, items...)
			continue
		}
		object := record(next)
		if reference, is := object["$ref"]; is {
			name := referred(reference)
			if name == "" {
				return nil, false
			}
			found = append(found, name)
		}
		pending = slices.AppendSeq(pending, maps.Values(object))
	}
	return found, true
}

// sameGraph reports that everything the standalone schema leads to is the same in
// the client schema.
func sameGraph(client, standalone any, root string) bool {
	alone, embedded := record(standalone), record(child(client, "definitions"))
	if alone == nil || embedded == nil {
		return false
	}
	seen, pending := map[string]bool{}, []string{root}
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[name] {
			continue
		}
		if len(seen) >= maximumDefinitions {
			return false
		}
		seen[name] = true
		expected := record(child(alone, "definitions", name))
		if name == root {
			expected = maps.Clone(alone)
			for _, own := range []string{"$schema", "definitions", "title"} {
				delete(expected, own)
			}
		}
		found := record(embedded[name])
		if found == nil || expected == nil || !reflect.DeepEqual(found, expected) {
			return false
		}
		named, ok := references(found)
		if !ok {
			return false
		}
		pending = append(pending, named...)
	}
	return true
}
