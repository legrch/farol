package mutation

import (
	"testing"
	"time"
)

func TestRetentionPolicyDefaultsAreTheApprovedValues(t *testing.T) {
	got := defaultRetentionPolicy()
	want := retentionPolicy{settled: 7 * 24 * time.Hour, unknown: 30 * 24 * time.Hour, overdue: 14 * 24 * time.Hour, groups: 256, bytes: 4 << 20, batch: 512}
	if got != want {
		t.Fatalf("approved values changed: %+v", got)
	}
	if got.bounded() != got || (retentionPolicy{}).bounded() != got {
		t.Fatal("zero or default policy is not the approved policy")
	}
}

func TestRetentionPolicyFloorsCannotBeShortened(t *testing.T) {
	short := retentionPolicy{settled: time.Hour, unknown: 2 * time.Hour, overdue: time.Second, groups: 1, bytes: 1, batch: 1}.bounded()
	if short.settled != retentionSettled || short.unknown != retentionUnknown {
		t.Fatalf("an age floor was lowered: %+v", short)
	}
	if short.overdue != time.Second || short.groups != 1 || short.bytes != 1 || short.batch != 1 {
		t.Fatalf("a trigger or batch value was overridden: %+v", short)
	}
	long := retentionPolicy{settled: 40 * 24 * time.Hour}.bounded()
	if long.settled != 40*24*time.Hour || long.unknown != long.settled {
		t.Fatalf("expiry may not come before the settled age: %+v", long)
	}
	if big := (retentionPolicy{batch: 1 << 20}).bounded(); big.batch != retentionBatch {
		t.Fatalf("a batch above 512 was kept: %d", big.batch)
	}
	if neg := (retentionPolicy{overdue: -1, groups: -1, bytes: -1, batch: -1}).bounded(); neg != defaultRetentionPolicy() {
		t.Fatalf("negative values were kept: %+v", neg)
	}
}
