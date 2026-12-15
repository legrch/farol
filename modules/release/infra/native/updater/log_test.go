package updater

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestReleaseHelperLogWritesSmallPhaseLines(t *testing.T) {
	dir := t.TempDir()
	operation, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Close()
	for _, phase := range []string{"waiting_for_exit", "new_installed", "rolled_back"} {
		write(operation, phase, "fixture_code")
	}
	data, err := os.ReadFile(filepath.Join(dir, "helper.log.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 || strings.Contains(string(data), dir) {
		t.Fatal(string(data))
	}
	for _, line := range lines {
		var value struct {
			Phase, Code, Timestamp string
			PID                    int
		}
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			t.Fatal(err)
		}
		if _, err := time.Parse(time.RFC3339Nano, value.Timestamp); err != nil {
			t.Fatal(err)
		}
		if value.Phase == "" || value.Code != "fixture_code" || value.PID != os.Getpid() {
			t.Fatal(value)
		}
	}
}

func TestReleaseHelperLogRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "untouched")
	if err := os.WriteFile(outside, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "helper.log.jsonl")); err != nil {
		t.Fatal(err)
	}
	operation, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer operation.Close()
	write(operation, "failed", "fixture")
	data, err := os.ReadFile(outside)
	if err != nil || string(data) != "unchanged" {
		t.Fatal(string(data), err)
	}
}

// helperLogDirectory is a disposable operation directory opened as the borrowed
// route the compositions log into.
func helperLogDirectory(t *testing.T) (string, *os.File) {
	t.Helper()
	dir := t.TempDir()
	operation, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = operation.Close() })
	return dir, operation
}

// helperLogRecords reads the log as "phase:code" in write order; every record
// names this process and a parseable UTC time, and nothing else.
func helperLogRecords(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "helper.log.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var records []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var value map[string]any
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			t.Fatal(err)
		}
		at, _ := value["timestamp"].(string)
		if _, err := time.Parse(time.RFC3339Nano, at); err != nil || !strings.HasSuffix(at, "Z") {
			t.Fatal("timestamp", line)
		}
		if pid, _ := value["pid"].(float64); int(pid) != os.Getpid() || len(value) != 4 {
			t.Fatal("record", line)
		}
		if !strings.HasPrefix(line, `{"phase":`) || !strings.Contains(line, `,"code":`) || !strings.Contains(line, `,"timestamp":`) || !strings.HasSuffix(line, `,"pid":`+strconv.Itoa(os.Getpid())+"}") {
			t.Fatal("field order", line)
		}
		records = append(records, value["phase"].(string)+":"+value["code"].(string))
	}
	return records
}

func requireHelperLog(t *testing.T, dir string, want ...string) {
	t.Helper()
	if got := helperLogRecords(t, dir); !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
		t.Fatalf("log records\n got %q\nwant %q", got, want)
	}
}

// The log refuses every leaf that is not this user's private single-link
// regular file and never follows or replaces one.
func TestReleaseHelperLogRefusesUnsafeLeaves(t *testing.T) {
	write(nil, "failed", "fixture") // Must not panic.
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, leaf string)
	}{
		{"group-readable", func(t *testing.T, leaf string) {
			if err := os.WriteFile(leaf, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(leaf, 0640); err != nil {
				t.Fatal(err)
			}
		}},
		{"hard-link", func(t *testing.T, leaf string) {
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, nil, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(other, leaf); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", func(t *testing.T, leaf string) {
			if err := os.Mkdir(leaf, 0700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, operation := helperLogDirectory(t)
			leaf := filepath.Join(dir, "helper.log.jsonl")
			tc.setup(t, leaf)
			before, err := os.Lstat(leaf)
			if err != nil {
				t.Fatal(err)
			}
			write(operation, "failed", "fixture")
			after, err := os.Lstat(leaf)
			if err != nil || after.Size() != before.Size() || after.Mode() != before.Mode() {
				t.Fatal("unsafe leaf written or changed", before, after, err)
			}
		})
	}
	t.Run("created-private", func(t *testing.T) {
		dir, operation := helperLogDirectory(t)
		write(operation, "starting", "")
		info, err := os.Lstat(filepath.Join(dir, "helper.log.jsonl"))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
			t.Fatal("log leaf", info, err)
		}
		requireHelperLog(t, dir, "starting:")
	})
}
