package policy

import (
	"strings"
	"testing"
)

// What a recorded host says of the further controls travels with the
// publications of a launch that may control tasks, and of no other.
func TestMeasuredControlsTravelBesideTheSavedFacts(t *testing.T) {
	digest, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	recorded := func(controls string) Asked {
		return Asked{Kind: "codexHost", Input: []byte(`{"executablePath":"/bin/codex","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"` + controls + `}`)}
	}
	message := `,"taskControls":{"message":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + digest + `","schemaSha256":"` + other + `"}}`

	var absent *Measured
	absent.Enable(true)
	absent.read(recorded(message))
	if absent.behind() || absent.publishing() != nil {
		t.Fatal("an absent owner held something")
	}

	off := new(Measured)
	off.read(recorded(message))
	if off.behind() || off.publishing() != nil {
		t.Fatal("a launch without control published a proof")
	}

	m := new(Measured)
	m.Enable(true)
	if m.behind() || m.publishing() != nil {
		t.Fatal("something was invented")
	}
	m.read(recorded(message))
	if !m.behind() {
		t.Fatal("a new proof is not owed to a publication")
	}
	got := m.publishing()
	if got == nil || got.ExecutableSha256 != digest || got.Message == nil || got.Message.SchemaSha256 != other || got.Interrupt != nil || m.behind() {
		t.Fatalf("published %+v", got)
	}
	// The same measurement again, and an input that says nothing, owe nothing.
	m.read(recorded(message))
	m.read(recorded(""))
	m.read(Asked{Kind: "codexHostFailure", Input: []byte(`{"failure":"unreachable"}`)})
	if m.behind() {
		t.Fatal("nothing moved")
	}
	// A check that proves nothing withdraws what an earlier one proved, and still
	// says that this Codex was asked.
	m.read(recorded(`,"taskControls":{}`))
	if !m.behind() {
		t.Fatal("a withdrawn proof is not owed to a publication")
	}
	if got := m.publishing(); got == nil || got.ExecutableSha256 != digest || got.Message != nil || got.Interrupt != nil || m.behind() {
		t.Fatalf("a withdrawn proof stayed published %+v", got)
	}
}
