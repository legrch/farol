//go:build darwin

package mutation

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readManifest(t *testing.T, g *retainRig) backupManifest {
	t.Helper()
	raw, err := os.ReadFile(g.retentionPath("backup", "mutations", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	m := decodeManifest(raw)
	if m == nil {
		t.Fatalf("manifest is not canonical: %s", raw)
	}
	return *m
}

func TestBackupFirstPassClonesTheDeletedGroupsAndIsWrittenOnce(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 31, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	g.start(at(secondStart), eagerPolicy)
	after := g.stored()
	m := readManifest(t, g)
	if m.Reason != "" || m.Covered != m.Groups || m.Groups == 0 || m.Files != len(original)-len(after) {
		t.Fatalf("manifest: %+v (deleted %d)", m, len(original)-len(after))
	}
	var covered []string
	for key, raw := range original {
		if _, kept := after[key]; kept {
			continue
		}
		covered = append(covered, key)
		got, err := os.ReadFile(g.retentionPath("backup", "mutations", "files", key))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("backup of %s: %v", key[:8], err)
		}
	}
	if m.Digest != keysDigest(covered) {
		t.Fatal("manifest digest does not match the covered keys")
	}
	// A later destructive pass writes no second backup.
	g.start(at(2*secondStart), eagerPolicy)
	if again := readManifest(t, g); again.Created != m.Created || again.Files != m.Files {
		t.Fatalf("a second backup was written: %+v", again)
	}
}

func TestBackupCapBoundsTheBackupNeverThePrune(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 32, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	g.start(at(secondStart), func(o *RetainOptions) { eagerPolicy(o); o.backupCap = 20 << 10 })
	m := readManifest(t, g)
	if m.Reason != backupPartial || m.Covered >= m.Groups || m.Bytes > 20<<10 {
		t.Fatalf("manifest: %+v", m)
	}
	gone := keptAfter(t, g, at(24*time.Hour), retentionPolicy{groups: 1})
	if len(g.stored()) != len(original)-len(gone) {
		t.Fatal("the backup cap blocked the prune")
	}
	if !strings.Contains(string(auditRaw(t, g)), backupPartial) {
		t.Fatal("the partial backup is not in the audit log")
	}
}

func auditRaw(t *testing.T, g *retainRig) []byte {
	t.Helper()
	var all []byte
	entries, err := os.ReadDir(g.retentionPath("audit"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		raw, _ := os.ReadFile(g.retentionPath("audit", e.Name()))
		all = append(all, raw...)
	}
	return all
}

func TestBackupSkippedBelowOneGiBFreeStillPrunes(t *testing.T) {
	g := newRig(t, newRetentionStore(t, 33, 60))
	original := g.stored()
	g.start(at(0), eagerPolicy)
	g.start(at(secondStart), func(o *RetainOptions) {
		eagerPolicy(o)
		o.free = func() (uint64, bool) { return backupFree - 1, true }
	})
	m := readManifest(t, g)
	if m.Reason != backupSkipped || m.Covered != 0 {
		t.Fatalf("manifest: %+v", m)
	}
	if _, err := os.Stat(g.retentionPath("backup", "mutations", "files")); err == nil {
		t.Fatal("a skipped backup holds files")
	}
	gone := keptAfter(t, g, at(24*time.Hour), retentionPolicy{groups: 1})
	if len(g.stored()) != len(original)-len(gone) || !strings.Contains(string(auditRaw(t, g)), backupSkipped) {
		t.Fatal("skip must prune and record the reason in the audit log")
	}
}

func TestBackupIsReleasedAfterThirtyDaysAndThreeStartsNeverSooner(t *testing.T) {
	for _, tc := range []struct {
		name     string
		age      time.Duration
		starts   int
		released bool
	}{
		{"young", 29 * day, 5, false},
		{"two starts", 31 * day, 1, false}, // this start is the second
		{"old and three starts", 31 * day, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, base := auditRetainer(t)
			dir := filepath.Join(base, "backup", "mutations")
			if err := os.MkdirAll(filepath.Join(dir, "files"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "files", "x"), []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
			raw, _ := encodeManifest(backupManifest{Version: 1, Class: retainClass, Created: clockOrigin.Add(-tc.age), Starts: tc.starts, Keys: []string{}})
			if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			for _, d := range []string{filepath.Join(base, "backup"), dir, filepath.Join(dir, "files")} {
				if err := os.Chmod(d, 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.backupTick(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, err := os.Stat(filepath.Join(dir, "files"))
			if released := err != nil; released != tc.released {
				t.Fatalf("released=%v, want %v", released, tc.released)
			}
			got, _ := os.ReadFile(filepath.Join(dir, "manifest.json"))
			m := decodeManifest(got)
			if m == nil || m.Starts != tc.starts+1 || m.Released != tc.released {
				t.Fatalf("manifest after the tick: %+v", m)
			}
		})
	}
}
