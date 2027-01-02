package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

// All fixtures and ports are synthetic. No test calls nativePorts, native
// inspection, process lookup, signaling, filesystem/profile or provider ports.
const testBoot = "12345678-1234-1234-1234-123456789abc"

func fixtureRequest() request {
	token, _ := lifetimeToken(testBoot, 1_700_000_000, 123456)
	return request{
		Action:      "signal",
		PID:         123,
		UID:         501,
		Token:       token,
		Signal:      "SIGTERM",
		Executable:  "/fixture/Owner's Farol" + electronSuffix,
		AppPath:     "/fixture/Owner's Farol/" + relativeAppPath,
		ProfilePath: "/fixture/Library/Application Support/Farol Dev",
	}
}

func requestJSON(q request) []byte {
	data, _ := json.Marshal(map[string]any{
		"action":      q.Action,
		"pid":         q.PID,
		"uid":         q.UID,
		"token":       q.Token,
		"signal":      q.Signal,
		"executable":  q.Executable,
		"appPath":     q.AppPath,
		"profilePath": q.ProfilePath,
	})
	return data
}

func present(q request) response {
	i := q.expected()
	return response{
		Status:   "present",
		identity: &i,
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func procArgs(executable string, argv ...string) []byte {
	raw := make([]byte, 4)
	binary.NativeEndian.PutUint32(raw, uint32(len(argv)))
	raw = append(raw, executable...)
	raw = append(raw, 0, 0, 0)
	for _, arg := range argv {
		raw = append(raw, arg...)
		raw = append(raw, 0)
	}
	// Deliberately invalid UTF-8 and sensitive-looking text in the unparsed tail.
	return append(raw, []byte("IGNORED_ENV=private\x00\xff\x00")...)
}

// matchesProcArgs says whether raw is the command line of the writer of q.
func matchesProcArgs(raw []byte, q request) bool {
	_, ok := parseProcCommand(raw, q)
	return ok
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("fixture read failure") }

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) { return 0, io.ErrShortWrite }

func TestCLI(t *testing.T) {
	q := fixtureRequest()
	noCall := ports{
		supported: true,
		inspect:   func(int) response { t.Fatal("unexpected port call"); return response{} },
	}
	for _, tc := range []struct {
		args  []string
		input io.Reader
	}{
		{[]string{"--pid=123"}, strings.NewReader(`{"action":"inspect","pid":123}`)},
		{nil, strings.NewReader(strings.Repeat(" ", maxRequestBytes+1))},
		{nil, failingReader{}}, {nil, strings.NewReader(`{"action":"inspect","pid":0}`)},
	} {
		var out bytes.Buffer
		if code := runCLI(tc.args, tc.input, &out, noCall); code != 2 || out.String() != "{\"status\":\"error\",\"reason\":\"INVALID_REQUEST\"}\n" {
			t.Fatalf("invalid CLI: %d %s", code, out.String())
		}
	}
	var out bytes.Buffer
	if runCLI(nil, strings.NewReader(`{"action":"inspect","pid":123}`), &out, ports{}) != 1 || !strings.Contains(out.String(), `"status":"unsupported"`) {
		t.Fatal("unsupported OS did not fail closed")
	}
	out.Reset()
	p := ports{
		supported: true,
		inspect:   func(int) response { return present(q) },
	}
	if runCLI(nil, strings.NewReader(`{"action":"inspect","pid":123}`), &out, p) != 0 {
		t.Fatal("inspect failed")
	}
	var fields map[string]any
	if json.Unmarshal(out.Bytes(), &fields) != nil || len(fields) != 4 || fields["pid"] != float64(q.PID) || fields["uid"] != float64(q.UID) || fields["token"] != q.Token || len(out.Bytes()) > maxResponseBytes {
		t.Fatalf("wrong bounded API response: %s", out.String())
	}
	if runCLI(nil, strings.NewReader(`{"action":"inspect","pid":123}`), shortWriter{}, p) != 1 {
		t.Fatal("ignored output failure")
	}
	for _, r := range []response{{Status: "absent"}, {
		Status: "unreadable",
		Reason: "INSPECTION_PERMISSION_DENIED",
	}, {Status: "sent"}, {Status: "refused"}, {Status: "unknown"}} {
		raw, _ := json.Marshal(r)
		if bytes.Contains(raw, []byte("token")) || bytes.Contains(raw, []byte("uid")) {
			t.Fatalf("leaked identity in non-present output: %s", raw)
		}
	}
}

func TestNamedWriterExclusion(t *testing.T) {
	q := fixtureRequest()
	for _, fixture := range []struct {
		raw    []byte
		status string
		reason string
	}{
		{procArgs(q.Executable, "Farol Dev", ""), "refused", "COMMAND_MISMATCH"},
		{procArgs("/other/writer"+electronSuffix, "Farol Dev", ""), "refused", "WRITER_EXECUTABLE_MISMATCH"},
		{procArgs(q.Executable, "Farol Dev", "unexpected"), "refused", "COMMAND_MISMATCH"},
		{procArgs(q.Executable, "Farol Dev", "", "", "", "", ""), "refused", "COMMAND_MISMATCH"},
		{[]byte{1, 2, 3}, "unreadable", "PROC_EXECUTABLE_UNREADABLE"},
	} {
		got := inspectProcCommand(fixture.raw, q)
		if got.Status != fixture.status || got.Reason != fixture.reason {
			t.Fatalf("wrong exclusion: %+v", got)
		}
	}
}
