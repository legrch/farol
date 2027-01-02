package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

type request struct {
	Action      string
	PID         int
	UID         uint32
	Token       string
	Signal      string
	Executable  string
	AppPath     string
	ProfilePath string
}

// Explicit keys also reject duplicate and differently-cased fields, which a
// struct decoder with DisallowUnknownFields alone would silently accept.
func object(data []byte, allowed ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, errInvalidRequest
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || !contains(allowed, key) {
			return nil, errInvalidRequest
		}
		if _, exists := fields[key]; exists {
			return nil, errInvalidRequest
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, errInvalidRequest
		}
		fields[key] = value
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, errInvalidRequest
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errInvalidRequest
	}
	return fields, nil
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func parseRequest(data []byte) (request, error) {
	var q request
	if len(data) > maxRequestBytes || !utf8.Valid(data) {
		return q, errInvalidRequest
	}
	f, err := object(data, "action", "pid", "uid", "token", "signal", "executable", "appPath", "profilePath")
	if err != nil || json.Unmarshal(f["action"], &q.Action) != nil || json.Unmarshal(f["pid"], &q.PID) != nil || !validPID(q.PID) {
		return q, errInvalidRequest
	}
	if q.Action == "inspect" && len(f) == 2 {
		return q, nil
	}
	if q.Action == "inspect" && len(f) == 5 && json.Unmarshal(f["executable"], &q.Executable) == nil && json.Unmarshal(f["appPath"], &q.AppPath) == nil && json.Unmarshal(f["profilePath"], &q.ProfilePath) == nil && validCommandScope(q) {
		return q, nil
	}
	if q.Action != "signal" || len(f) != 8 || json.Unmarshal(f["signal"], &q.Signal) != nil || !validSignal(q.Signal) {
		return q, errInvalidRequest
	}
	if json.Unmarshal(f["uid"], &q.UID) != nil || json.Unmarshal(f["token"], &q.Token) != nil ||
		json.Unmarshal(f["executable"], &q.Executable) != nil || json.Unmarshal(f["appPath"], &q.AppPath) != nil || json.Unmarshal(f["profilePath"], &q.ProfilePath) != nil ||
		!validToken(q.Token) || !validCommandScope(q) {
		return q, errInvalidRequest
	}
	return q, nil
}

func (q request) expected() identity {
	return identity{
		PID:   q.PID,
		UID:   q.UID,
		Token: q.Token,
	}
}

// The launcher selects the physically canonical owned writer root. These lexical
// checks permit only its Electron binary and matching built Dev entrypoint;
// they do not independently prove realpath, ownership or run marker.
func validDevPaths(executable, appPath string) bool {
	if !canonicalPath(executable) || !canonicalPath(appPath) {
		return false
	}
	if strings.HasSuffix(executable, coreElectronSuffix) {
		root := strings.TrimSuffix(executable, coreElectronSuffix)
		return canonicalPath(root) && appPath == root+"/"+coreAppPath
	}
	for _, suffix := range []string{devElectronSuffix, electronSuffix} {
		if strings.HasSuffix(executable, suffix) {
			root := strings.TrimSuffix(executable, suffix)
			return canonicalPath(root) && appPath == root+"/"+relativeAppPath
		}
	}
	return false
}

func validCommandScope(q request) bool {
	return validDevPaths(q.Executable, q.AppPath) && canonicalPath(q.ProfilePath) &&
		(strings.HasSuffix(q.ProfilePath, "/Farol Dev") || strings.HasSuffix(q.ProfilePath, "/Farol DEV"))
}

func canonicalPath(value string) bool {
	if len(value) > 2048 || !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "\x00\r\n") {
		return false
	}
	for _, part := range strings.Split(value[1:], "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func validPID(pid int) bool {
	return pid > 0 && pid <= maxPID
}

func validSignal(signal string) bool {
	return signal == "SIGTERM" || signal == "SIGKILL"
}

func validBootToken(boot string) bool {
	if len(boot) != 36 {
		return false
	}
	for i, c := range boot {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
