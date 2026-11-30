//go:build darwin

package mutation

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// auditRetainer is a retainer over a bare disposable retention directory: only
// the audit and backup helpers use it.
func auditRetainer(t *testing.T) (*retainer, string) {
	t.Helper()
	base, err := os.MkdirTemp("", "retain-audit-")
	if err != nil {
		t.Fatal(err)
	}
	if base, err = filepath.EvalSymlinks(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	if err := os.Chmod(base, 0700); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Open(base, dirFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	var s unix.Stat_t
	if err := unix.Fstat(fd, &s); err != nil {
		t.Fatal(err)
	}
	p := &retainer{ret: fd, uid: s.Uid, device: s.Dev, opt: RetainOptions{}.defaulted()}
	p.trust = retentionTrust{now: clockOrigin, born: clockBorn, gate: retentionOpen}
	return p, base
}

func fakeLine(t *testing.T, n int, size int, written time.Time) auditLine {
	t.Helper()
	key := fmt.Sprintf("%064x.json", n)
	entry, full := newAuditEntry(written, []string{key}, []int64{int64(size)}, []time.Time{written}, [][]byte{bytes.Repeat([]byte{byte(n)}, size)})
	_, short := entry.digestOnly()
	return auditLine{entry: entry, full: full, short: short}
}

func auditFiles(t *testing.T, base string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(base, "audit"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestAuditAppendSkipsAnIdThatIsAlreadyPresent(t *testing.T) {
	p, base := auditRetainer(t)
	line := fakeLine(t, 1, 100, clockOrigin)
	for i := 0; i < 3; i++ {
		if err := p.auditAppend(sliceLines([]auditLine{line})); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(base, "audit", auditCurrent))
	if err != nil || bytes.Count(raw, []byte("\n")) != 1 {
		t.Fatalf("a retried pass duplicated its entry: %q %v", raw, err)
	}
	info, _ := os.Stat(filepath.Join(base, "audit", auditCurrent))
	if info.Mode().Perm() != 0600 {
		t.Fatalf("audit mode %v", info.Mode())
	}
}

func TestAuditRotatesAtFourMiBAndKeepsEveryEntry(t *testing.T) {
	p, base := auditRetainer(t)
	var lines []auditLine
	for n := 0; n < 30; n++ {
		lines = append(lines, fakeLine(t, n, 300<<10, clockOrigin))
	}
	if err := p.auditAppend(sliceLines(lines)); err != nil {
		t.Fatal(err)
	}
	files := auditFiles(t, base)
	if len(files) < 2 {
		t.Fatalf("no rotation: %v", files)
	}
	for _, f := range files {
		info, _ := os.Stat(filepath.Join(base, "audit", f))
		if info.Size() > auditSegment+(500<<10) {
			t.Fatalf("segment %s is %d bytes", f, info.Size())
		}
	}
	segments, _, err := auditSegmentsOf(openAudit(t, base))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range segments {
		for _, id := range s.ids {
			ids[id] = true
		}
	}
	if len(ids) != len(lines) {
		t.Fatalf("%d entries survive of %d", len(ids), len(lines))
	}
}

func openAudit(t *testing.T, base string) int {
	t.Helper()
	fd, err := unix.Open(filepath.Join(base, "audit"), dirFlags, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	return fd
}

func TestAuditEightUnexpiredSegmentsMakeNewEntriesDigestOnlyAndDiscardNothing(t *testing.T) {
	p, base := auditRetainer(t)
	var lines []auditLine
	for n := 0; n < 90; n++ {
		lines = append(lines, fakeLine(t, n, 400<<10, clockOrigin))
	}
	if err := p.auditAppend(sliceLines(lines)); err != nil {
		t.Fatal(err)
	}
	if got := len(auditFiles(t, base)); got != auditSegments {
		t.Fatalf("%d segments, want exactly %d", got, auditSegments)
	}
	segments, _, err := auditSegmentsOf(openAudit(t, base))
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, s := range segments {
		for _, id := range s.ids {
			ids[id] = true
		}
	}
	if len(ids) != len(lines) {
		t.Fatalf("%d entries kept of %d: an entry was discarded", len(ids), len(lines))
	}
	// The closed segments hold full entries; the overflow went digest-only.
	for _, f := range auditFiles(t, base) {
		raw, _ := os.ReadFile(filepath.Join(base, "audit", f))
		digestOnly := bytes.Count(raw, []byte(`"bytes_retained":false`))
		if f != auditCurrent && digestOnly != 0 {
			t.Fatalf("closed segment %s holds a digest-only entry", f)
		}
		if f == auditCurrent {
			if digestOnly == 0 {
				t.Fatal("no overflow entry is digest-only")
			}
			for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
				if bytes.Contains(line, []byte(`"bytes_retained":false`)) && bytes.Contains(line, []byte(`"raw"`)) {
					t.Fatal("a digest-only entry kept its bytes")
				}
			}
		}
	}
}

func auditFilesIfAny(base string) []string {
	entries, _ := os.ReadDir(filepath.Join(base, "audit"))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestAuditPurgesOnlySegmentsWhoseNewestEntryIsOlderThanOneHundredEightyDays(t *testing.T) {
	p, base := auditRetainer(t)
	old := fakeLine(t, 1, 2<<20, clockOrigin.Add(-181*day))
	young := fakeLine(t, 2, 2<<20, clockOrigin.Add(-179*day))
	for _, l := range []auditLine{old, young, fakeLine(t, 3, 2<<20, clockOrigin)} {
		if err := p.auditAppend(sliceLines([]auditLine{l})); err != nil {
			t.Fatal(err)
		}
	}
	if len(auditFiles(t, base)) != 3 {
		t.Fatalf("setup: %v", auditFiles(t, base))
	}
	if err := p.auditPurge(t.Context(), clockOrigin); err != nil {
		t.Fatal(err)
	}
	files := auditFiles(t, base)
	if len(files) != 2 {
		t.Fatalf("purge left %v", files)
	}
	if _, err := os.Stat(filepath.Join(base, "audit", "audit-1.jsonl")); err == nil {
		t.Fatal("the 181-day segment survived")
	}
}

func TestAuditIgnoresADamagedWholeLineAndNeverRewritesIt(t *testing.T) {
	p, base := auditRetainer(t)
	if err := os.Mkdir(filepath.Join(base, "audit"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "audit", auditCurrent)
	if err := os.WriteFile(path, []byte("not json\n"), 0600); err != nil {
		t.Fatal(err)
	}
	line := fakeLine(t, 1, 10, clockOrigin)
	if err := p.auditAppend(sliceLines([]auditLine{line})); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !bytes.HasPrefix(raw, []byte("not json\n")) || !bytes.HasSuffix(raw, line.full) {
		t.Fatalf("the damaged line was rewritten or the entry is missing: %.80q", raw)
	}
}

func TestAuditTornTailIsCutAtTheLastWholeLineAndLaterAppendsWork(t *testing.T) {
	p, base := auditRetainer(t)
	first, second := fakeLine(t, 1, 50, clockOrigin), fakeLine(t, 2, 50, clockOrigin)
	if err := p.auditAppend(sliceLines([]auditLine{first})); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "audit", auditCurrent)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(second.full[:len(second.full)/2]) // a short append: no newline
	f.Close()
	if err := p.auditAppend(sliceLines([]auditLine{second})); err != nil {
		t.Fatalf("a torn tail blocked the log: %v", err)
	}
	raw, _ := os.ReadFile(path)
	if !bytes.Equal(raw, append(append([]byte{}, first.full...), second.full...)) {
		t.Fatalf("log is not exactly the two whole entries: %d bytes", len(raw))
	}
}

func TestAuditDoesNotTrustAnIdWhoseBytesAreDamaged(t *testing.T) {
	p, base := auditRetainer(t)
	line := fakeLine(t, 1, 100, clockOrigin)
	bad := bytes.Replace(line.full, []byte(`"raw":"`), []byte(`"raw":"AAAA`), 1)
	if bytes.Equal(bad, line.full) {
		t.Fatal("fixture")
	}
	if err := os.Mkdir(filepath.Join(base, "audit"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(base, "audit", auditCurrent)
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := p.auditAppend(sliceLines([]auditLine{line})); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !bytes.HasSuffix(raw, line.full) {
		t.Fatal("a damaged copy of the same id suppressed the replacement entry")
	}
}

func TestAuditRefusesAnExpiryWhenTheCurrentSegmentIsPastItsHardBound(t *testing.T) {
	p, _ := auditRetainer(t)
	var lines []auditLine
	for n := 0; n < 90; n++ {
		lines = append(lines, fakeLine(t, n, 400<<10, clockOrigin))
	}
	if err := p.auditAppend(sliceLines(lines)); err != nil {
		t.Fatal(err)
	}
	// Digest-only entries are small; enough of them pass the slack and are refused.
	var many []auditLine
	for n := 0; n < 20000; n++ {
		many = append(many, fakeLine(t, 100000+n, 1, clockOrigin))
	}
	if err := p.auditAppend(sliceLines(many)); !errors.Is(err, errAuditFull) {
		t.Fatalf("an unbounded audit log: %v", err)
	}
}
