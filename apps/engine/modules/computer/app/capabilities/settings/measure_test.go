package settings

import "testing"

func TestMeasuresLeavesAnAbsentWriterAlone(t *testing.T) {
	(*Capability)(nil).Measure(true, func() bool { t.Fatal("queried without a writer"); return false })
}

// A launch without task control offers nothing and owes no publication. With it,
// what is held is behind until a publication that carried it is acknowledged, and
// only the measurement still held is taken back.
func TestAMeasurementIsOfferedAndTakenBack(t *testing.T) {
	var m measurement
	first, second := measuredOf(chosenDigest, true), measuredOf(otherDigest, true)
	if m.remember(first) != nil || m.offered() != nil || m.behind() {
		t.Fatal("offered without task control", m)
	}
	m.enabled = true
	if m.offered() != first || !m.behind() {
		t.Fatal("not offered", m)
	}
	m.acknowledge(m.offered())
	if m.behind() {
		t.Fatal("behind after the acknowledgement")
	}
	if previous := m.remember(second); previous != first || !m.behind() {
		t.Fatal(previous)
	}
	m.undo(first, nil)
	if m.held != second {
		t.Fatal("another's measurement was taken back", m.held)
	}
	m.undo(second, first)
	if m.held != first || m.behind() {
		t.Fatal("not taken back", m.held)
	}
}
