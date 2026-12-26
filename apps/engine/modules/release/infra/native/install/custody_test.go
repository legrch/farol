package install

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	installdomain "github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
)

func openCustody(t *testing.T, dir string) *custody {
	t.Helper()
	c, err := Files{}.OpenCustody(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c.(*custody)
}

func TestOpenCustody(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "custody")
	c := openCustody(t, dir)
	if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != 0700 || !info.IsDir() {
		t.Fatalf("custody directory = %v, %v", info, err)
	}
	if info, err := os.Lstat(filepath.Join(dir, "lock")); err != nil || info.Mode() != 0600 {
		t.Fatalf("lock = %v, %v", info, err)
	}
	if second, err := (Files{}).OpenCustody(dir); second != nil || code(err) != "INSTALL_BUSY" {
		t.Fatalf("second holder = %v, %v", second, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Files{}.OpenCustody(dir)
	if err != nil {
		t.Fatalf("released custody refused: %v", err)
	}
	again.Close()

	if c, err := (Files{}).OpenCustody(filepath.Join(root, "missing", "custody")); c != nil || code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
		t.Fatalf("custody without parent = %v, %v", c, err)
	}
	shared := filepath.Join(root, "shared")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shared, 0750); err != nil {
		t.Fatal(err)
	}
	if c, err := (Files{}).OpenCustody(shared); c != nil || code(err) != "INSTALL_PRIVATE_DIRECTORY_INVALID" {
		t.Fatalf("shared custody = %v, %v", c, err)
	}
	for name, prepare := range map[string]func(string) error{
		"lock mode": func(dir string) error { return os.WriteFile(filepath.Join(dir, "lock"), nil, 0644) },
		"lock link": func(dir string) error {
			target := filepath.Join(dir, "target")
			if err := os.WriteFile(target, nil, 0600); err != nil {
				return err
			}
			return os.Symlink(target, filepath.Join(dir, "lock"))
		},
		"lock directory": func(dir string) error { return os.Mkdir(filepath.Join(dir, "lock"), 0700) },
	} {
		dir := filepath.Join(root, strings.ReplaceAll(name, " ", "-"))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := prepare(dir); err != nil {
			t.Fatal(err)
		}
		if c, err := (Files{}).OpenCustody(dir); c != nil || code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("%s: %v, %v", name, c, err)
		}
	}
}

func TestCustodyPrevious(t *testing.T) {
	c := openCustody(t, filepath.Join(t.TempDir(), "custody"))
	if data, present, err := c.Previous(); data != nil || present || err != nil {
		t.Fatalf("absent record = %q, %t, %v", data, present, err)
	}
	current := filepath.Join(c.dir, "current.json")
	record := []byte(`{"schema":"farol.bootstrap-install/1","phase":"completed"}`)
	if err := os.WriteFile(current, record, 0600); err != nil {
		t.Fatal(err)
	}
	if data, present, err := c.Previous(); string(data) != string(record) || !present || err != nil {
		t.Fatalf("record = %q, %t, %v", data, present, err)
	}
	for name, prepare := range map[string]func() error{
		"mode":      func() error { return os.WriteFile(current, record, 0644) },
		"oversized": func() error { return os.WriteFile(current, []byte(strings.Repeat(" ", 4097)), 0600) },
		"directory": func() error { return os.Mkdir(current, 0700) },
		"symlink": func() error {
			target := filepath.Join(c.dir, "elsewhere.json")
			if err := os.WriteFile(target, record, 0600); err != nil {
				return err
			}
			return os.Symlink(target, current)
		},
	} {
		if err := os.RemoveAll(current); err != nil {
			t.Fatal(err)
		}
		if err := prepare(); err != nil {
			t.Fatal(err)
		}
		if data, present, err := c.Previous(); data != nil || present || code(err) != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
			t.Fatalf("%s: %q, %t, %v", name, data, present, err)
		}
	}
}

// Each phase replaces the same current.json through one temporary name and
// leaves only it, private, in the directory.
func TestCustodyWriteReplacesTheRecord(t *testing.T) {
	c := openCustody(t, filepath.Join(t.TempDir(), "custody"))
	manifest, _ := json.Marshal(map[string]any{"x": 1})
	record := installdomain.Record{Schema: installdomain.Schema, ID: strings.Repeat("a", 32), Version: "0.5.20", Manifest: manifest}
	for _, phase := range []string{"pending", "refused", "completed"} {
		record.Phase = phase
		data, err := installdomain.Encode(record)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Write(record.ID, data); err != nil {
			t.Fatal(err)
		}
		stored, err := os.ReadFile(filepath.Join(c.dir, "current.json"))
		if err != nil || string(stored) != string(data) {
			t.Fatalf("%s record = %s, %v", phase, stored, err)
		}
		info, err := os.Lstat(filepath.Join(c.dir, "current.json"))
		if err != nil || info.Mode() != 0600 {
			t.Fatalf("%s record mode = %v, %v", phase, info, err)
		}
		entries, err := os.ReadDir(c.dir)
		if err != nil || len(entries) != 2 {
			t.Fatalf("%s left %d entries, %v", phase, len(entries), err)
		}
		previous, present, err := c.Previous()
		if err != nil || !present || string(previous) != string(data) {
			t.Fatalf("%s read back = %q, %v", phase, previous, err)
		}
	}
}

func TestCustodyWriteFailures(t *testing.T) {
	data := []byte(`{"phase":"pending"}`)
	id := strings.Repeat("a", 32)
	t.Run("leftover temporary", func(t *testing.T) {
		c := openCustody(t, filepath.Join(t.TempDir(), "custody"))
		if err := os.WriteFile(filepath.Join(c.dir, "."+id+".tmp"), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := c.Write(id, data); code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("error = %v", err)
		}
		if _, err := os.Lstat(filepath.Join(c.dir, "current.json")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("current.json written: %v", err)
		}
	})
	// The directory is permanent and every installation uses its own name, so a
	// temporary left by a failed write would stay for ever.
	t.Run("flush refused", func(t *testing.T) {
		c, err := Files{flush: func(*os.File) error { return syscall.ENOSPC }}.OpenCustody(filepath.Join(t.TempDir(), "custody"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.Write(id, data); code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("error = %v", err)
		}
		entries, err := os.ReadDir(c.(*custody).dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != "lock" {
			t.Fatalf("left %v, %v", entries, err)
		}
	})
	t.Run("missing directory", func(t *testing.T) {
		c := openCustody(t, filepath.Join(t.TempDir(), "custody"))
		missing := &custody{dir: filepath.Join(c.dir, "missing"), lock: c.lock}
		if err := missing.Write(id, data); code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("rename refused", func(t *testing.T) {
		c := openCustody(t, filepath.Join(t.TempDir(), "custody"))
		if err := os.Mkdir(filepath.Join(c.dir, "current.json"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := c.Write(id, data); code(err) != "INSTALL_CUSTODY_OUTCOME_UNKNOWN" {
			t.Fatalf("error = %v", err)
		}
		if _, err := os.Lstat(filepath.Join(c.dir, "."+id+".tmp")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("temporary remains: %v", err)
		}
	})
}

// The application's startup settles this record in TypeScript and this reader
// takes it: adoption.test.ts produces exactly these bytes.
func TestPreviousReadsTheRecordStartupSettles(t *testing.T) {
	settled, err := os.ReadFile("testdata/installer-custody-record.json")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "custody")
	c := openCustody(t, dir)
	if err := os.WriteFile(filepath.Join(dir, "current.json"), settled, 0600); err != nil {
		t.Fatal(err)
	}
	record, present, err := c.Previous()
	if err != nil || !present {
		t.Fatalf("present=%t error=%v", present, err)
	}
	if err := installdomain.AdmitPrevious(record, publisher.Pin{}); err != nil {
		t.Fatalf("settled record not admitted: %v", err)
	}
}
