package mutation

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRetainOptionsDefaultsAndFloors(t *testing.T) {
	o := RetainOptions{policy: retentionPolicy{settled: time.Hour, unknown: time.Hour}, passes: 99}.defaulted()
	if o.policy.settled < retentionSettled || o.policy.unknown < retentionUnknown {
		t.Fatalf("a test seam shortened a floor: %+v", o.policy)
	}
	if o.passes != retainPasses || o.capacity != retainCapacity || o.interval != retainInterval || o.delay != retainDelay || o.backupCap != backupBytes {
		t.Fatalf("defaults: %+v", o)
	}
	if (RetainOptions{delay: -1}).defaulted().delay != 0 {
		t.Fatal("a negative delay means none")
	}
}

func TestRetainPlanFileIsCanonicalAndValidated(t *testing.T) {
	key := strings.Repeat("a", 64) + ".json"
	plan := retainPlanFile{Version: 1, Class: retainClass, Original: retainInode{1, 2}, Stage: retainInode{1, 3}, Deleted: []string{key}, Expired: []string{}}
	raw, err := encodeRetainPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeRetainPlan(raw); got == nil || got.Stage != plan.Stage {
		t.Fatal("round trip")
	}
	for name, bad := range map[string][]byte{
		"noncanonical": bytes.Replace(raw, []byte(`"version":1`), []byte(`"version": 1`), 1),
		"garbage":      []byte("{"),
		"trailing":     append(append([]byte{}, raw...), '{', '}'),
	} {
		if decodeRetainPlan(bad) != nil {
			t.Fatalf("%s accepted", name)
		}
	}
	for name, mutate := range map[string]func(*retainPlanFile){
		"same inode":   func(p *retainPlanFile) { p.Stage = p.Original },
		"zero inode":   func(p *retainPlanFile) { p.Original = retainInode{} },
		"bad key":      func(p *retainPlanFile) { p.Deleted = []string{"../x"} },
		"unsorted":     func(p *retainPlanFile) { p.Deleted = []string{key, strings.Repeat("0", 64) + ".json"} },
		"nil list":     func(p *retainPlanFile) { p.Expired = nil },
		"other class":  func(p *retainPlanFile) { p.Class = "sessions" },
		"other schema": func(p *retainPlanFile) { p.Version = 2 },
	} {
		p := plan
		mutate(&p)
		if p.valid() {
			t.Fatalf("%s accepted", name)
		}
	}
}

func TestAuditEntryIdsAreStableAndDigestOnlyDropsTheBytes(t *testing.T) {
	when := clockOrigin
	keys := []string{strings.Repeat("a", 64) + ".json", strings.Repeat("b", 64) + ".json"}
	build := func(raw1 string) (auditEntry, []byte) {
		return newAuditEntry(when, keys, []int64{3, 3}, []time.Time{when, when}, [][]byte{[]byte(raw1), []byte("two")})
	}
	a, line := build("one")
	b, _ := build("one")
	c, _ := build("uno")
	if a.ID != b.ID || a.ID == c.ID {
		t.Fatal("the id must identify the keys and bytes")
	}
	short, shortLine := a.digestOnly()
	if short.Retained || len(shortLine) >= len(line) || bytes.Contains(shortLine, []byte(`"raw"`)) || short.Group[0].SHA256 != a.Group[0].SHA256 || a.Group[0].Raw == nil {
		t.Fatalf("digest-only: %s", shortLine)
	}
	ev, _ := newAuditEvent(when, backupSkipped, "x")
	if ev.Event != auditEvent || ev.Reason != backupSkipped || ev.ID == "" {
		t.Fatalf("event: %+v", ev)
	}
}

func TestBackupManifestIsCanonical(t *testing.T) {
	m := backupManifest{Version: 1, Class: retainClass, Created: clockOrigin, Groups: 3, Covered: 2, Keys: []string{}, Digest: keysDigest([]string{"b", "a"}), Reason: backupPartial}
	raw, err := encodeManifest(m)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeManifest(raw); got == nil || got.Covered != 2 {
		t.Fatal("round trip")
	}
	if decodeManifest(bytes.Replace(raw, []byte(`"covered": 2`), []byte(`"covered":2`), 1)) != nil || decodeManifest([]byte("{}")) != nil {
		t.Fatal("a non-canonical manifest was accepted")
	}
	if keysDigest([]string{"b", "a"}) != keysDigest([]string{"a", "b"}) {
		t.Fatal("the digest depends on order")
	}
}

func TestRetainLifeStartsOnceAndStopJoins(t *testing.T) {
	var l retainLife
	l.stop() // nothing registered: returns, and refuses any later start
	if l.begin(func() {}, nil) {
		t.Fatal("a stopped lifetime accepted a worker")
	}
	var m retainLife
	done := make(chan struct{})
	stopped := false
	if !m.begin(func() { stopped = true; close(done) }, done) || m.begin(func() {}, nil) {
		t.Fatal("begin must succeed exactly once")
	}
	m.stop()
	if !stopped {
		t.Fatal("stop did not cancel")
	}
}
