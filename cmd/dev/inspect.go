package main

import (
	"bytes"
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf8"
)

// kern.procargs2 contains argc (native int32), executable NUL, padding NULs,
// argc argv strings, then environment. Parse exactly argc strings; never parse
// or emit the remaining environment. No shell quoting or command-line splitting.
// Only an independently parsed different executable excludes a named process
// from this writer. Unsupported argv of the same binary remains a blocker.
func inspectProcessCommand(executable string, raw []byte, q request) response {
	if !canonicalPath(executable) {
		return response{
			Status: "unreadable",
			Reason: "PROC_EXECUTABLE_UNREADABLE",
		}
	}
	if executable != q.Executable {
		return response{
			Status: "refused",
			Reason: "WRITER_EXECUTABLE_MISMATCH",
		}
	}
	return inspectProcCommand(raw, q)
}

func inspectProcCommand(raw []byte, q request) response {
	if !validCommandScope(q) || len(raw) < 5 || len(raw) > maxProcArgsBytes {
		return response{
			Status: "unreadable",
			Reason: "PROC_EXECUTABLE_UNREADABLE",
		}
	}
	end := bytes.IndexByte(raw[4:], 0)
	if end < 1 || end > 2048 || !utf8.Valid(raw[4:4+end]) || !canonicalPath(string(raw[4:4+end])) {
		return response{
			Status: "unreadable",
			Reason: "PROC_EXECUTABLE_UNREADABLE",
		}
	}
	if string(raw[4:4+end]) != q.Executable {
		return response{
			Status: "refused",
			Reason: "WRITER_EXECUTABLE_MISMATCH",
		}
	}
	observed, ok := parseProcCommand(raw, q)
	if !ok {
		return response{
			Status: "refused",
			Reason: "COMMAND_MISMATCH",
		}
	}
	return observed
}

func parseProcCommand(raw []byte, q request) (response, bool) {
	if !validCommandScope(q) || len(raw) < 4 || len(raw) > maxProcArgsBytes {
		return response{}, false
	}
	argc := int(binary.NativeEndian.Uint32(raw[:4]))
	if argc < 3 || argc > 7 {
		return response{}, false
	}
	rest := raw[4:]
	readString := func() (string, bool) {
		end := bytes.IndexByte(rest, 0)
		if end < 0 || end > 2048 {
			return "", false
		}
		value := string(rest[:end])
		rest = rest[end+1:]
		return value, utf8.ValidString(value)
	}
	executable, ok := readString()
	if !ok || executable != q.Executable {
		return response{}, false
	}
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	argv0, ok := readString()
	if !ok {
		return response{}, false
	}
	if argv0 != q.Executable {
		return response{}, false
	}
	app, ok := readString()
	if !ok || app != q.AppPath {
		return response{}, false
	}
	profile, ok := readString()
	if !ok || profile != "--farol-dev-user-data-dir="+q.ProfilePath {
		return response{}, false
	}
	seen := make(map[string]bool)
	for i := 3; i < argc; i++ {
		flag, ok := readString()
		if !ok || seen[flag] || !contains([]string{
			"--preview-window-mode=secondary-visible", "--preview-window-mode=hidden", "--built-in-display-only", "--allow-primary-display", "--display=secondary",
		}, flag) {
			return response{}, false
		}
		seen[flag] = true
	}
	return response{
		Status:      "present",
		Executable:  executable,
		AppPath:     app,
		ProfilePath: strings.TrimPrefix(profile, "--farol-dev-user-data-dir="),
	}, true
}

// Preserve integer microseconds, never float milliseconds or whole seconds.
func lifetimeToken(boot string, seconds, microseconds int64) (string, bool) {
	boot = strings.ToLower(boot)
	if !validBootToken(boot) || seconds <= 0 || microseconds < 0 || microseconds >= 1_000_000 ||
		seconds > ((1<<63-1)-microseconds)/1_000_000 {
		return "", false
	}
	return "darwin-v1:" + boot + ":" + strconv.FormatInt(seconds*1_000_000+microseconds, 10), true
}

func validToken(token string) bool {
	parts := strings.Split(token, ":")
	if len(parts) != 3 || parts[0] != "darwin-v1" || !validBootToken(parts[1]) {
		return false
	}
	start, err := strconv.ParseInt(parts[2], 10, 64)
	return err == nil && start >= 1_000_000 && strconv.FormatInt(start, 10) == parts[2]
}

func match(expected identity, observed response) (response, bool) {
	if observed.Status == "absent" || observed.Status == "unreadable" {
		return response{
			Status: observed.Status,
			Reason: observed.Reason,
		}, false
	}
	if observed.Status != "present" || observed.identity == nil ||
		!validPID(observed.identity.PID) || !validToken(observed.identity.Token) {
		return response{
			Status: "unreadable",
			Reason: "IDENTITY_UNREADABLE",
		}, false
	}
	if *observed.identity != expected {
		return response{
			Status: "refused",
			Reason: "IDENTITY_MISMATCH",
		}, false
	}
	return response{}, true
}
