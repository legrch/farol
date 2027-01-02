package process

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWatchdogPrepareIsCheckedFieldByField(t *testing.T) {
	now := time.UnixMilli(1_000_000)
	valid := func() map[string]any {
		return map[string]any{
			"type":        "prepare",
			"id":          strings.Repeat("a", 64),
			"executable":  "/bin/sh",
			"args":        []any{"-c", ""},
			"cwd":         "/work",
			"environment": map[string]any{"PATH": "/bin", "_e1": ""},
			"stdinBase64": "aQBi",
			"deadlineAt":  now.UnixMilli() + watchdogLifetimeMillis,
		}
	}
	parse := func(message map[string]any) (watchdogOrder, bool) {
		raw, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		return parseWatchdogPrepare(append(raw, '\n'), now)
	}
	order, ok := parse(valid())
	if !ok || order.id != strings.Repeat("a", 64) || order.executable != "/bin/sh" || order.cwd != "/work" ||
		!slices.Equal(order.arguments, []string{"-c", ""}) || !maps.Equal(order.variables, map[string]string{
		"PATH": "/bin",
		"_e1":  "",
	}) ||
		string(order.stdin) != "i\x00b" || !order.deadline.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("valid prepare: %v %+v", ok, order)
	}
	variables := func(count int) map[string]any {
		many := map[string]any{}
		for index := range count {
			many["V"+strconv.Itoa(index)] = ""
		}
		return many
	}
	zeros := func(size int) string { return base64.StdEncoding.EncodeToString(make([]byte, size)) }
	for name, change := range map[string]map[string]any{
		"most arguments":      {"args": slices.Repeat([]any{""}, 4096)},
		"longest arguments":   {"args": []any{strings.Repeat("a", 512*1024-1), "b"}},
		"most variables":      {"environment": variables(64)},
		"longest environment": {"environment": map[string]any{"A": strings.Repeat("a", 65534)}},
		"longest input":       {"stdinBase64": zeros(1024 * 1024)},
		"no input":            {"stdinBase64": ""},
		"nearest deadline":    {"deadlineAt": now.UnixMilli() + 1},
	} {
		message := valid()
		maps.Copy(message, change)
		if _, ok := parse(message); !ok {
			t.Errorf("%s: refused", name)
		}
	}
	for name, change := range map[string]map[string]any{
		"type":                {"type": "Prepare"},
		"short id":            {"id": strings.Repeat("a", 63)},
		"upper case id":       {"id": strings.Repeat("A", 64)},
		"id with a line end":  {"id": strings.Repeat("a", 64) + "\n"},
		"relative executable": {"executable": "bin/sh"},
		"NUL in executable":   {"executable": "/bin/\x00"},
		"relative directory":  {"cwd": "work"},
		"NUL in directory":    {"cwd": "/work\x00"},
		"no arguments":        {"args": nil},
		"a null argument":     {"args": []any{nil}},
		"a number argument":   {"args": []any{1}},
		"NUL in an argument":  {"args": []any{"a\x00"}},
		"too many arguments":  {"args": slices.Repeat([]any{""}, 4097)},
		"too long arguments":  {"args": []any{strings.Repeat("a", 512*1024), "b"}},
		"no environment":      {"environment": nil},
		"environment list":    {"environment": []any{}},
		"variable name":       {"environment": map[string]any{"1A": ""}},
		"variable line end":   {"environment": map[string]any{"A\n": ""}},
		"null variable":       {"environment": map[string]any{"A": nil}},
		"NUL in a variable":   {"environment": map[string]any{"A": "\x00"}},
		"too many variables":  {"environment": variables(65)},
		"too long variables":  {"environment": map[string]any{"A": strings.Repeat("a", 65535)}},
		"null input":          {"stdinBase64": nil},
		"unpadded input":      {"stdinBase64": "QQ"},
		"input line break":    {"stdinBase64": "aQ\nBi"},
		"input spare bits":    {"stdinBase64": "QR=="},
		"too long input":      {"stdinBase64": zeros(1024*1024 + 1)},
		"deadline now":        {"deadlineAt": now.UnixMilli()},
		"deadline too late":   {"deadlineAt": now.UnixMilli() + watchdogLifetimeMillis + 1},
		"fractional deadline": {"deadlineAt": float64(now.UnixMilli()) + 1.5},
		"text deadline":       {"deadlineAt": "1000001"},
		"an extra field":      {"extra": true},
	} {
		message := valid()
		maps.Copy(message, change)
		if _, ok := parse(message); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	for name := range valid() {
		message := valid()
		delete(message, name)
		if _, ok := parse(message); ok {
			t.Errorf("without %s: accepted", name)
		}
	}
	raw, _ := json.Marshal(valid())
	for name, text := range map[string]string{
		"repeated field": strings.Replace(string(raw), `{`, `{"cwd":"/other",`, 1),
		"other case":     strings.Replace(string(raw), `"cwd"`, `"Cwd"`, 1),
		"second value":   string(raw) + "{}",
		"cut":            string(raw[:len(raw)-1]),
		"invalid UTF-8":  strings.Replace(string(raw), "/work", "/w\xff", 1),
		"null":           "null",
		"nothing":        "",
	} {
		if _, ok := parseWatchdogPrepare([]byte(text), now); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestWatchdogControlHasNothingButItsTypeAndID(t *testing.T) {
	if control, ok := parseWatchdogControl([]byte(`{"type":"stop","id":"a"}` + "\n")); !ok || control != (watchdogControl{
		Type: "stop",
		ID:   "a",
	}) {
		t.Fatal("valid control refused")
	}
	for _, raw := range []string{`{"type":"stop"}`, `{"type":"stop","id":null}`, `{"type":"stop","id":1}`, `{"type":"stop","id":"a","pid":1}`,
		`{"type":"stop","type":"stop","id":"a"}`, `[]`, `null`, ``} {
		if _, ok := parseWatchdogControl([]byte(raw)); ok {
			t.Errorf("%s: accepted", raw)
		}
	}
}

func TestLongestWatchdogPrepareFitsTheChannel(t *testing.T) {
	path := "/" + strings.Repeat("<", 4095)
	arguments := slices.Repeat([]string{"\x01"}, wrappedArguments)
	arguments[0] = strings.Repeat("<", wrappedTextBytes-wrappedArguments+1)
	raw, err := json.Marshal(watchdogPrepare{
		Type:        "prepare",
		ID:          strings.Repeat("a", 64),
		Executable:  path,
		Args:        arguments,
		Cwd:         path,
		Environment: map[string]string{"A": strings.Repeat("&", commandTextBytes)},
		Stdin:       base64.StdEncoding.EncodeToString(make([]byte, watchdogStdinBytes)),
		Deadline:    time.Now().UnixMilli(),
	})
	if err != nil || len(raw)+1 > watchdogInputLimit {
		t.Fatal(err, len(raw))
	}
}
