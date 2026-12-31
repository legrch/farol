package source

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

func text(v any) string {
	s, _ := v.(string)
	return s
}

func obj(v any) map[string]any {
	o, _ := v.(map[string]any)
	return o
}

func yes(v any) bool {
	b, _ := v.(bool)
	return b
}

func closed(o map[string]any, required, optional string) bool {
	if o == nil {
		return false
	}
	for _, k := range strings.Fields(required) {
		if _, ok := o[k]; !ok {
			return false
		}
	}
	allowed := strings.Fields(required + " " + optional)
	for k := range o {
		found := false
		for _, name := range allowed {
			if k == name {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func nonempty(s string, max int) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	units := 0
	for _, r := range s {
		units += utf16.RuneLen(r)
		if units > max {
			return false
		}
	}
	return true
}
