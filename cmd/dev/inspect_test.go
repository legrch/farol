package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestLifetimeToken(t *testing.T) {
	a, ok := lifetimeToken(strings.ToUpper(testBoot), 1_700_000_000, 1)
	b, _ := lifetimeToken(testBoot, 1_700_000_000, 2)
	c, _ := lifetimeToken("22345678-1234-1234-1234-123456789abc", 1_700_000_000, 1)
	if !ok || !validToken(a) || a == b || a == c || !strings.HasSuffix(a, ":1700000000000001") {
		t.Fatal("lost boot or microsecond precision")
	}
	for _, token := range []string{"", a + ":extra", strings.Replace(a, ":170", ":0170", 1), strings.Replace(a, ":170", ":+170", 1), "darwin-v1:" + testBoot + ":9223372036854775808", "darwin-v1:" + testBoot + ":1"} {
		if validToken(token) {
			t.Errorf("accepted token %s", token)
		}
	}
	for _, tv := range [][2]int64{{0, 0}, {-1, 0}, {1, -1}, {1, 1_000_000}, {1<<63 - 1, 0}} {
		if _, ok := lifetimeToken(testBoot, tv[0], tv[1]); ok {
			t.Errorf("accepted invalid timeval %v", tv)
		}
	}
	if _, ok := lifetimeToken("not-a-boot", 1, 0); ok {
		t.Fatal("accepted invalid boot")
	}
}

func TestQualifiedCommandInspection(t *testing.T) {
	q := fixtureRequest()
	q.Action, q.UID, q.Token, q.Signal = "inspect", 0, "", ""
	raw, _ := json.Marshal(map[string]any{
		"action":      "inspect",
		"pid":         q.PID,
		"executable":  q.Executable,
		"appPath":     q.AppPath,
		"profilePath": q.ProfilePath,
	})
	if got, err := parseRequest(raw); err != nil || got != q {
		t.Fatalf("qualified inspect: %+v %v", got, err)
	}
	for _, input := range []map[string]any{
		{"action": "inspect", "pid": q.PID, "executable": q.Executable},
		{"action": "inspect", "pid": q.PID, "appPath": q.AppPath},
		{
			"action":     "inspect",
			"pid":        q.PID,
			"executable": "/Applications/Farol.app/Contents/MacOS/Farol",
			"appPath":    q.AppPath,
		},
		{"action": "inspect", "pid": q.PID, "executable": q.Executable, "appPath": "/other/" + relativeAppPath},
		{"action": "inspect", "pid": q.PID, "executable": q.Executable, "appPath": q.AppPath, "uid": 501},
	} {
		raw, _ := json.Marshal(input)
		if _, err := parseRequest(raw); err == nil {
			t.Fatal("accepted partial/crossed inspect")
		}
	}
	for _, status := range []string{"present", "absent", "unreadable", "refused"} {
		inspections, commands := 0, 0
		p := ports{
			supported: true,
			inspect:   func(pid int) response { inspections++; return present(fixtureRequest()) },
			command: func(got request) response {
				commands++
				if got != q {
					t.Fatal("changed command scope")
				}
				return response{Status: status}
			},
		}
		r := execute(q, p)
		if r.Status != status || commands != 1 || r.CommandVerified != (status == "present") || inspections != 1+boolInt(status == "present") {
			t.Fatalf("unqualified command: %+v inspections=%d", r, inspections)
		}
	}
	count := 0
	p := ports{
		supported: true,
		inspect: func(int) response {
			count++
			r := present(fixtureRequest())
			if count == 2 {
				r.Token, _ = lifetimeToken(testBoot, 1_700_000_000, 123457)
			}
			return r
		},
		command: func(request) response { return response{Status: "present"} },
	}
	if r := execute(q, p); r.Status != "refused" || r.CommandVerified {
		t.Fatal("accepted changed lifetime after command inspection")
	}
	p.command = nil
	if r := execute(q, p); r.Status != "unreadable" || r.CommandVerified {
		t.Fatal("qualified missing command owner")
	}
}

func TestProcArgs(t *testing.T) {
	q := fixtureRequest()
	for _, flags := range [][]string{nil, {"--preview-window-mode=secondary-visible"}, {"--preview-window-mode=secondary-visible", "--built-in-display-only", "--allow-primary-display"}} {
		argv := append([]string{q.Executable, q.AppPath, "--farol-dev-user-data-dir=" + q.ProfilePath}, flags...)
		if !matchesProcArgs(procArgs(q.Executable, argv...), q) {
			t.Fatalf("rejected valid argv: %v", argv)
		}
	}
	for _, argc := range []int{2, 3, 5} {
		argv := make([]string, argc)
		argv[0] = "Farol Dev"
		if matchesProcArgs(procArgs(q.Executable, argv...), q) {
			t.Fatal("accepted erased renamed Dev argv")
		}
	}
	invalid := [][]byte{
		nil, {1, 2, 3}, procArgs("/bin/sleep", q.Executable, q.AppPath),
		procArgs(q.Executable, "/bin/sleep", q.AppPath), procArgs(q.Executable, q.Executable),
		procArgs(q.Executable, q.Executable, "/foreign/main.cjs"),
		procArgs(q.Executable, q.Executable, "./"+relativeAppPath),
		procArgs(q.Executable, q.Executable, q.AppPath, "--farol-dev-user-data-dir=/other"),
		procArgs(q.Executable, q.Executable, q.AppPath, "--type=renderer"),
		procArgs(q.Executable, q.Executable, q.AppPath, "--built-in-display-only", "--built-in-display-only"),
		procArgs(q.Executable, q.Executable, q.AppPath, ""),
		procArgs("/Applications/Farol.app/Contents/MacOS/Farol", "Farol Dev", ""),
		procArgs(q.Executable, "Farol", ""),
		procArgs(q.Executable, "Farol Dev --farol-dev-user-data-dir=/foreign", ""),
		procArgs(q.Executable, "Farol Dev", "--type=renderer"),
		procArgs(q.Executable, "Farol Dev", "--acceptance-profile"),
		procArgs(q.Executable, "Farol Dev", "unexpected"),
		procArgs(q.Executable, "Farol Dev"),
		bytes.Repeat([]byte{0}, maxProcArgsBytes+1),
	}
	truncated := procArgs(q.Executable, q.Executable, q.AppPath)
	invalid = append(invalid, truncated[:len(truncated)-len("IGNORED_ENV=private\x00\xff\x00")-1])
	for i, raw := range invalid {
		if matchesProcArgs(raw, q) {
			t.Errorf("accepted invalid procargs fixture %d", i)
		}
	}
	for _, root := range []string{"", "/", "/fixture/../foreign", "/fixture//foreign", "/fixture/foreign/", "/fixture/\x00foreign"} {
		if validDevPaths(root+electronSuffix, root+"/"+relativeAppPath) {
			t.Errorf("accepted unsafe writer root %q", root)
		}
	}
}
