package handoff

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const savedAttempt = "12345678-1234-4234-8234-123456789abc"
const savedDeep = "deep-test-" + savedAttempt + ".json"

func savedReaders() WorkReaders {
	return WorkReaders{
		Settings: func(raw []byte) (*int64, error) {
			switch string(raw) {
			case "settings", "settings2":
				v := int64(42)
				return &v, nil
			case "blocked":
				return nil, errors.New("blocked")
			default:
				return nil, errors.New("invalid")
			}
		},
		Tasks: func(raw []byte) (bool, error) {
			switch string(raw) {
			case "clear", "clear2":
				return true, nil
			case "blocked":
				return false, nil
			default:
				return false, errors.New("invalid")
			}
		},
		Journal: func(raw []byte, attempt string, allowSettled bool) (bool, error) {
			switch string(raw) {
			case "clear", "clear2":
				return true, nil
			case "blocked":
				return false, nil
			case "settled":
				return attempt == savedAttempt && allowSettled, nil
			default:
				return false, errors.New("invalid")
			}
		},
	}
}

func savedState(t *testing.T) (string, *os.File) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return dir, f
}

func savedWrite(t *testing.T, root, name, data string) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func savedInspect(t *testing.T, root *os.File, allow bool, wantError bool) {
	t.Helper()
	inspect := savedReaders().Inspect
	if allow {
		inspect = savedReaders().InspectAfterDrain
	}
	_, err := inspect(context.Background(), root)
	if (err != nil) != wantError {
		t.Fatalf("Inspect error = %v, wantError %v", err, wantError)
	}
}

func TestSavedWorkMissingAndValid(t *testing.T) {
	dir, state := savedState(t)
	savedInspect(t, state, false, false)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("missing records created: %v, %v", entries, err)
	}
	savedWrite(t, dir, "config.json", "settings")
	savedWrite(t, dir, "live-tasks/live-tasks.json", "clear")
	savedWrite(t, dir, "chatgpt-task-journal/chatgpt-task-journal.json", "clear")
	savedWrite(t, dir, savedDeep, "clear")
	got, err := savedReaders().Inspect(context.Background(), state)
	if err != nil || got == nil || *got != 42 {
		t.Fatalf("Inspect = %v, %v", got, err)
	}
}

func TestSavedWorkBlockingAndSettled(t *testing.T) {
	for _, tc := range []struct {
		name, path, data string
		allow, fail      bool
	}{
		{"task", "live-tasks/live-tasks.json", "blocked", false, true},
		{"shared strict", "chatgpt-task-journal/chatgpt-task-journal.json", "settled", false, true},
		{"shared allowed", "chatgpt-task-journal/chatgpt-task-journal.json", "settled", true, true},
		{"deep strict", savedDeep, "settled", false, true},
		{"deep allowed", savedDeep, "settled", true, false},
		{"deep blocked", savedDeep, "blocked", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, state := savedState(t)
			savedWrite(t, dir, tc.path, tc.data)
			savedInspect(t, state, tc.allow, tc.fail)
		})
	}
}

func TestSavedWorkChangedBetweenScans(t *testing.T) {
	for _, tc := range []struct {
		name, path, before, after string
		replace                   bool
	}{
		{"deep inode", savedDeep, "clear", "clear", true},
		{"deep bytes", savedDeep, "clear", "clear2", false},
		{"config same expiry", "config.json", "settings", "settings2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, state := savedState(t)
			savedWrite(t, dir, tc.path, tc.before)
			_, err := savedReaders().inspect(context.Background(), state, false, func() {
				p := filepath.Join(dir, tc.path)
				if tc.replace {
					tmp := p + ".replacement"
					if e := os.WriteFile(tmp, []byte(tc.after), 0600); e != nil {
						t.Fatal(e)
					}
					if e := os.Rename(tmp, p); e != nil {
						t.Fatal(e)
					}
				} else {
					if e := os.WriteFile(p, []byte(tc.after), 0600); e != nil {
						t.Fatal(e)
					}
				}
			})
			if err == nil {
				t.Fatal("changed records accepted")
			}
		})
	}
}

func TestSavedWorkUnsafeRecords(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "mode", "directory", "oversized", "malformed deep", "legacy"} {
		t.Run(kind, func(t *testing.T) {
			dir, state := savedState(t)
			p := filepath.Join(dir, "config.json")
			switch kind {
			case "symlink":
				savedWrite(t, dir, "other", "settings")
				if err := os.Symlink("other", p); err != nil {
					t.Fatal(err)
				}
			case "hardlink":
				savedWrite(t, dir, "other", "settings")
				if err := os.Link(filepath.Join(dir, "other"), p); err != nil {
					t.Fatal(err)
				}
			case "mode":
				savedWrite(t, dir, "config.json", "settings")
				if err := os.Chmod(p, 0644); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(p, 0700); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				savedWrite(t, dir, "config.json", strings.Repeat("x", 256*1024+1))
			case "malformed deep":
				savedWrite(t, dir, "deep-test-invalid.json", "clear")
			case "legacy":
				if err := os.Symlink("missing", filepath.Join(dir, "product-settings.json")); err != nil {
					t.Fatal(err)
				}
			}
			r := savedReaders()
			r.Settings = func([]byte) (*int64, error) { t.Fatal("unsafe settings decoded"); return nil, nil }
			r.Journal = func([]byte, string, bool) (bool, error) { t.Fatal("malformed filename decoded"); return false, nil }
			if _, err := r.Inspect(t.Context(), state); err == nil {
				t.Fatal("unsafe record accepted")
			}

		})
	}
}

func TestSavedWorkCancelled(t *testing.T) {
	_, state := savedState(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := savedReaders().Inspect(ctx, state); err == nil {
		t.Fatal("cancelled inspection succeeded")
	}
}

func TestSavedWorkCancellationKeepsBorrowedState(t *testing.T) {
	for _, when := range []string{"history", "between", "final settings"} {
		t.Run(when, func(t *testing.T) {
			dir, state := savedState(t)
			savedWrite(t, dir, "config.json", "settings")
			savedWrite(t, dir, savedDeep, "clear")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := savedReaders()
			settings, journal := r.Settings, r.Journal
			reads := 0
			r.Settings = func(data []byte) (*int64, error) {
				reads++
				if when == "final settings" && reads == 2 {
					cancel()
				}
				return settings(data)
			}
			r.Journal = func(raw []byte, attempt string, allow bool) (bool, error) {
				if when == "history" {
					cancel()
				}
				return journal(raw, attempt, allow)
			}
			expiry, err := r.inspect(ctx, state, false, func() {
				if when == "between" {
					cancel()
				}
			})
			if ctx.Err() == nil || err == nil || expiry != nil {
				t.Fatal("canceled inspection returned authority", expiry, err)
			}
			if _, err := state.Stat(); err != nil {
				t.Fatal("borrowed descriptor lost", err)
			}
			got, err := savedReaders().Inspect(t.Context(), state)
			if err != nil || got == nil || *got != 42 {
				t.Fatal(got, err)
			}
		})
	}
}
