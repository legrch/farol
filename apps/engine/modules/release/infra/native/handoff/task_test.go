package handoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestLegacyTasks(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	check := func(wantCount int, wantTime int64) {
		t.Helper()
		n, ts, err := LegacyTasks(context.Background(), f)
		if err != nil || n != wantCount || ts != wantTime {
			t.Fatalf("got %d %d %v, want %d %d", n, ts, err, wantCount, wantTime)
		}
	}
	check(0, 0)
	root := filepath.Join(state, "secure-mcp-connector", "computer-authority", "codex-task-journal")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	task := filepath.Join(root, "task")
	if err := os.Mkdir(task, 0700); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(task, "record")
	if err := os.WriteFile(record, []byte("not read"), 0600); err != nil {
		t.Fatal(err)
	}
	preference := filepath.Join(root, "project-preference-selections-"+"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err := os.WriteFile(preference, nil, 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 123456789)
	if err := os.Chtimes(record, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(task, stamp.Add(-time.Hour), stamp.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	check(1, stamp.UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if n, _, err := LegacyTasks(ctx, f); err == nil || n != 0 {
		t.Fatal("canceled observation succeeded")
	}
	if err := os.Symlink("task", filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if n, _, err := LegacyTasks(context.Background(), f); err == nil || n != 0 {
		t.Fatal("symlink accepted")
	}
}

func TestLegacyTasksLimitsAndPrivateRoot(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(state, "secure-mcp-connector", "computer-authority", "codex-task-journal")
	task := filepath.Join(root, "task")
	if err := os.MkdirAll(task, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(state)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for i := 0; i < 81; i++ {
		if err := os.WriteFile(filepath.Join(task, fmt.Sprint(i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if n, _, err := LegacyTasks(context.Background(), f); err == nil || n != 0 {
		t.Fatal("record limit accepted")
	}
	must(t, os.Remove(filepath.Join(task, "80")))
	if count, _, err := LegacyTasks(t.Context(), f); err != nil || count != 1 {
		t.Fatal("private journal at record limit", count, err)
	}
	n := native(t.Context())
	observe := n.named
	changed := false
	n.named = func(fd int, name string, st *unix.Stat_t, flags int) error {
		err := observe(fd, name, st, flags)
		if name == "codex-task-journal" && err == nil {
			st.Uid++
			changed = true
		}
		return err
	}
	if count, _, err := LegacyTasks(context.WithValue(t.Context(), nativeKey{}, n), f); !changed || err == nil || count != 0 {
		t.Fatal("foreign owner accepted", changed, count, err)
	}
	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	if n, _, err := LegacyTasks(context.Background(), f); err == nil || n != 0 {
		t.Fatal("public journal accepted")
	}
}

func TestLegacyTasksRechecksRouteAndRecords(t *testing.T) {
	for _, fault := range []string{"missing then appeared", "journal replaced", "record rewritten"} {
		t.Run(fault, func(t *testing.T) {
			state := t.TempDir()
			must(t, os.Chmod(state, 0700))
			root := filepath.Join(state, "secure-mcp-connector", "computer-authority", "codex-task-journal")
			task := filepath.Join(root, "task")
			record := filepath.Join(task, "record")
			must(t, os.MkdirAll(filepath.Dir(root), 0700))
			if fault != "missing then appeared" {
				must(t, os.MkdirAll(task, 0700))
				must(t, os.WriteFile(record, []byte("original"), 0600))
			}
			f, err := os.Open(state)
			must(t, err)
			defer f.Close()
			n := native(t.Context())
			observe := n.named
			changed := false
			n.named = func(fd int, name string, st *unix.Stat_t, flags int) error {
				err := observe(fd, name, st, flags)
				if !changed {
					switch {
					case fault == "missing then appeared" && name == "codex-task-journal" && err == unix.ENOENT:
						must(t, os.Mkdir(root, 0700))
						changed = true
					case fault == "journal replaced" && name == "record":
						must(t, os.Rename(root, root+".old"))
						must(t, os.Mkdir(root, 0700))
						changed = true
					case fault == "record rewritten" && name == "record":
						must(t, os.WriteFile(record, []byte("later bytes"), 0600))
						changed = true
					}
				}
				return err
			}
			count, newest, err := LegacyTasks(context.WithValue(t.Context(), nativeKey{}, n), f)
			if !changed || err == nil || count != 0 || newest != 0 {
				t.Fatal("unstable observation", changed, count, newest, err)
			}
		})
	}
}

// The observation of a profile is a hash over these bytes: the order and the
// width of every fingerprint field are part of it.
func TestFingerprintNameHashesEveryFieldInOrder(t *testing.T) {
	stream := sha256.New()
	fingerprintName(stream, "a", fingerprint{Device: 2, Inode: 3, Mode: unix.S_IFDIR, UID: 6, GID: 7, Links: 5, Size: 8, MtimeSec: 9, MtimeNano: 10, CtimeSec: 11, CtimeNano: 12})
	want := []byte{0, 0, 0, 1, 'a'}
	for _, wide := range []uint64{2, 3} {
		want = binary.BigEndian.AppendUint64(want, wide)
	}
	for _, narrow := range []uint32{unix.S_IFDIR, 6, 7} {
		want = binary.BigEndian.AppendUint32(want, narrow)
	}
	for _, wide := range []uint64{5, 8, 9, 10, 11, 12} {
		want = binary.BigEndian.AppendUint64(want, wide)
	}
	if got := sha256.Sum256(want); !bytes.Equal(stream.Sum(nil), got[:]) {
		t.Fatal("the hashed bytes changed")
	}
	if !(fingerprint{Mode: unix.S_IFDIR | 0o700}).directory() {
		t.Fatal("a directory mode was not reported as a directory")
	}
}
