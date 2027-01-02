package server

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

// issue is one thing that is wrong with a value, in the words and the spelling
// of the schema library of the JavaScript server: a client was always shown
// them.
type issue struct {
	expected string
	values   []string
	path     []string // each step is spelled as JSON
	message  string
}

// schema finds what is wrong with a value; a nil value is one that is absent.
type schema func(raw json.RawMessage, path []string) []issue

type field struct {
	name     string
	optional bool
	value    schema
}

func required(name string, value schema) field {
	return field{name, false, value}
}

func optional(name string, value schema) field {
	return field{name, true, value}
}

func kindOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "undefined"
	}
	switch raw[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

func mismatch(expected string, raw json.RawMessage, path []string) []issue {
	return []issue{{
		expected: expected,
		path:     path,
		message:  "Invalid input: expected " + expected + ", received " + kindOf(raw),
	}}
}

func below(path []string, step string) []string {
	return append(path[:len(path):len(path)], step)
}

func plain(kind string) schema {
	return func(raw json.RawMessage, path []string) []issue {
		if kindOf(raw) != kind {
			return mismatch(kind, raw, path)
		}
		return nil
	}
}

func shape(fields ...field) schema {
	return func(raw json.RawMessage, path []string) (found []issue) {
		read, ok := members(raw)
		if !ok {
			return mismatch("object", raw, path)
		}
		for _, f := range fields {
			value, present := read[f.name]
			if !present && f.optional {
				continue
			}
			found = append(found, f.value(value, below(path, string(quote(nil, f.name))))...)
		}
		return found
	}
}

// record is an object whose values all have one schema, nil for any value.
func record(value schema) schema {
	return func(raw json.RawMessage, path []string) (found []issue) {
		if kindOf(raw) != "object" {
			return mismatch("record", raw, path)
		}
		if value == nil {
			return nil
		}
		// The issues come in the order of the members, which a map has not.
		read := json.NewDecoder(bytes.NewReader(raw))
		_, _ = read.Token()
		for read.More() {
			name, _ := read.Token()
			var member json.RawMessage
			if key, ok := name.(string); ok && read.Decode(&member) == nil {
				found = append(found, value(member, below(path, string(quote(nil, key))))...)
			}
		}
		return found
	}
}

func list(value schema) schema {
	return func(raw json.RawMessage, path []string) (found []issue) {
		var read []json.RawMessage
		if kindOf(raw) != "array" || json.Unmarshal(raw, &read) != nil {
			return mismatch("array", raw, path)
		}
		for i, member := range read {
			found = append(found, value(member, below(path, strconv.Itoa(i)))...)
		}
		return found
	}
}

func choice(values ...string) schema {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = string(quote(nil, value))
	}
	return func(raw json.RawMessage, path []string) []issue {
		value, ok := text(raw)
		for _, allowed := range values {
			if ok && value == allowed {
				return nil
			}
		}
		return []issue{{
			values:  quoted,
			path:    path,
			message: "Invalid option: expected one of " + strings.Join(quoted, "|"),
		}}
	}
}

func both(first, second schema) schema {
	return func(raw json.RawMessage, path []string) []issue {
		return append(first(raw, path), second(raw, path)...)
	}
}

// spelled is the message of the library's error: its issues as indented JSON.
func spelled(issues []issue) string {
	items := func(values []string) string { return "[\n      " + strings.Join(values, ",\n      ") + "\n    ]" }
	found := make([]string, len(issues))
	for i, one := range issues {
		var out strings.Builder
		out.WriteString("  {\n    ")
		if one.values == nil {
			out.WriteString(`"expected": "` + one.expected + `",` + "\n    " + `"code": "invalid_type",`)
		} else {
			out.WriteString(`"code": "invalid_value",` + "\n    " + `"values": ` + items(one.values) + ",")
		}
		out.WriteString("\n    " + `"path": ` + items(one.path) + ",\n    " + `"message": ` + string(quote(nil, one.message)) + "\n  }")
		found[i] = out.String()
	}
	return "[\n" + strings.Join(found, ",\n") + "\n]"
}

// schemas are the values a client sends that the server looks into.
type schemas struct {
	initialize schema
	list       schema
	call       schema
	current    schema
	envelope   schema
	filter     schema
}

func newSchemas() schemas {
	words, flag, any := plain("string"), plain("boolean"), record(nil)
	icon := shape(required("src", words), optional("mimeType", words), optional("sizes", list(words)), optional("theme", choice("light", "dark")))
	implementation := shape(required("name", words), optional("title", words), optional("icons", list(icon)),
		required("version", words), optional("websiteUrl", words), optional("description", words))
	form := both(shape(optional("applyDefaults", flag)), any)
	capabilities := []field{
		optional("experimental", record(any)),
		optional("sampling", shape(optional("context", any), optional("tools", any))),
		optional("elicitation", both(shape(optional("form", form), optional("url", any)), any)),
		optional("roots", shape(optional("listChanged", flag))),
	}
	extensions := optional("extensions", record(any))
	tasks := optional("tasks", shape(optional("list", any), optional("cancel", any), optional("requests", shape(
		optional("sampling", shape(optional("createMessage", any))), optional("elicitation", shape(optional("create", any)))))))
	older := append(capabilities[:len(capabilities):len(capabilities)], tasks, extensions)
	newer := append(capabilities[:len(capabilities):len(capabilities)], extensions)
	named := []field{required("name", words), optional("arguments", any)}
	return schemas{
		initialize: shape(required("protocolVersion", words), required("capabilities", shape(older...)), required("clientInfo", implementation)),
		list:       shape(optional("cursor", words)),
		call:       shape(append([]field{optional("task", shape(optional("ttl", plain("number"))))}, named...)...),
		current:    shape(named...),
		envelope: shape(required(keyVersion, words), optional(keyClient, implementation), required(keyCapabilities, shape(newer...)),
			optional(keyLogLevel, choice("debug", "info", "notice", "warning", "error", "critical", "alert", "emergency"))),
		filter: shape(optional("toolsListChanged", flag), optional("promptsListChanged", flag), optional("resourcesListChanged", flag),
			optional("resourceSubscriptions", list(words))),
	}
}
