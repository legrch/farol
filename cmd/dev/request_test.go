package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParser(t *testing.T) {
	q := fixtureRequest()
	for _, name := range []string{"SIGTERM", "SIGKILL"} {
		q.Signal = name
		got, err := parseRequest(requestJSON(q))
		if err != nil || got != q {
			t.Fatalf("signal parse: %v %v", got, err)
		}
	}
	if got, err := parseRequest([]byte(`{"action":"inspect","pid":2147483647}`)); err != nil || got.PID != maxPID {
		t.Fatalf("inspect parse: %v %v", got, err)
	}
	invalid := []string{
		``, `null`, `[]`, `{}`, `{"action":"inspect"}`, `{"action":"inspect","pid":null}`,
		`{"action":"inspect","pid":0}`, `{"action":"inspect","pid":-1}`,
		`{"action":"inspect","pid":2147483648}`, `{"action":"inspect","pid":1.0}`,
		`{"action":"inspect","pid":"123"}`, `{"action":"inspect","pid":true}`,
		`{"action":"inspect","pid":123,"pid":123}`, `{"Action":"inspect","pid":123}`,
		`{"action":"inspect","pid":123,"extra":1}`, `{"action":"inspect","pid":123} {}`,
		`{"action":"inspect","pid":123} false`, `{"action":"inspect","pid":123,}`,
		`{"action":"inspect","pid":123,"signal":"SIGTERM"}`,
		`{"action":"signal","pid":123}`, strings.Repeat(" ", maxRequestBytes+1),
	}
	for _, input := range invalid {
		if _, err := parseRequest([]byte(input)); err == nil {
			t.Errorf("accepted invalid JSON: %.100s", input)
		}
	}
	for _, field := range []string{"action", "pid", "uid", "token", "signal", "executable", "appPath", "profilePath"} {
		var values map[string]any
		_ = json.Unmarshal(requestJSON(fixtureRequest()), &values)
		values[field] = nil
		data, _ := json.Marshal(values)
		if _, err := parseRequest(data); err == nil {
			t.Errorf("accepted null %s", field)
		}
		delete(values, field)
		data, _ = json.Marshal(values)
		if _, err := parseRequest(data); err == nil {
			t.Errorf("accepted missing %s", field)
		}
	}
	for field, values := range map[string][]any{
		"uid":         {-1, 4294967296, "501", 501.5},
		"token":       {"", "ps lstart", fixtureRequest().Token + "\x00"},
		"signal":      {"SIGINT", "SIGSTOP", "9"},
		"executable":  {"/bin/sleep", "/Applications/Farol.app/Contents/MacOS/Farol"},
		"appPath":     {"/other/" + relativeAppPath, relativeAppPath},
		"profilePath": {"", "/fixture/Farol", "/fixture/../Farol Dev"},
	} {
		for _, value := range values {
			var data map[string]any
			_ = json.Unmarshal(requestJSON(fixtureRequest()), &data)
			data[field] = value
			raw, _ := json.Marshal(data)
			if _, err := parseRequest(raw); err == nil {
				t.Errorf("accepted invalid %s", field)
			}
		}
	}
	if _, err := parseRequest([]byte{'{', '"', 0xff, '"', ':', '1', '}'}); err == nil {
		t.Fatal("accepted invalid UTF-8")
	}
}

func TestOrdinarySecondaryDisplayCommand(t *testing.T) {
	q := fixtureRequest()
	if !matchesProcArgs(procArgs(q.Executable, q.Executable, q.AppPath, "--farol-dev-user-data-dir="+q.ProfilePath, "--display=secondary"), q) {
		t.Fatal("ordinary secondary Dev command refused")
	}
	for _, flag := range []string{"--display=primary", "--display", "--display=secondary --farol-dev-user-data-dir=/other"} {
		if matchesProcArgs(procArgs(q.Executable, q.Executable, q.AppPath, "--farol-dev-user-data-dir="+q.ProfilePath, flag), q) {
			t.Fatalf("accepted unexpected display command %q", flag)
		}
	}
}

func TestDevBundlePaths(t *testing.T) {
	root := "/fixture/Owner's Farol"
	for _, suffix := range []string{electronSuffix, devElectronSuffix} {
		if !validDevPaths(root+suffix, root+"/"+relativeAppPath) {
			t.Fatal("Dev executable refused", suffix)
		}
		if validDevPaths(root+suffix, "/other/"+relativeAppPath) {
			t.Fatal("foreign entry admitted")
		}
		q := fixtureRequest()
		q.Executable = root + suffix
		q.AppPath = root + "/" + relativeAppPath
		if r := inspectProcCommand(procArgs(q.Executable, q.Executable, q.AppPath, "--farol-dev-user-data-dir="+q.ProfilePath), q); r.Status != "present" {
			t.Fatalf("bundle command: %+v", r)
		}
	}
}

func TestProtectedCoreDevBundlePaths(t *testing.T) {
	root := "/fixture/Owner's Farol"
	executable := root + coreElectronSuffix
	app := root + "/" + coreAppPath
	if !validDevPaths(executable, app) {
		t.Fatal("protected Dev tuple refused")
	}
	for _, other := range []string{root + "/" + relativeAppPath, "/other/" + coreAppPath} {
		if validDevPaths(executable, other) {
			t.Fatal("mismatched Dev tuple admitted")
		}
	}
	q := fixtureRequest()
	q.Executable, q.AppPath = executable, app
	if r := inspectProcCommand(procArgs(executable, executable, app, "--farol-dev-user-data-dir="+q.ProfilePath), q); r.Status != "present" {
		t.Fatalf("protected command: %+v", r)
	}
}
