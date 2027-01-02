package publication

import "testing"

func TestAgentAccessCoversTheSelectedSandbox(t *testing.T) {
	a := AgentAccess{
		Commands: "full",
		Allowed:  true,
		Read:     true,
	}
	if !a.Covers("read-only") || a.Covers("workspace-write") || a.Covers("unknown") {
		t.Fatal(a)
	}
	a.Write = true
	if !a.Covers("workspace-write") {
		t.Fatal(a)
	}
	a.Commands = "workspace"
	if a.Covers("read-only") {
		t.Fatal(a)
	}
	a.Commands = "full"
	if !a.Covers("read-only") {
		t.Fatal(a)
	}
	a.Excluded = true
	if a.Covers("read-only") {
		t.Fatal(a)
	}
}

func TestSavedTasksNeedReadAcrossTheWholeFolder(t *testing.T) {
	a := AgentAccess{
		Commands: "none",
		Read:     true,
	}
	if !a.CanRead() || a.Covers("read-only") || a.Covers("workspace-write") {
		t.Fatal(a)
	}
	a.Excluded = true
	if a.CanRead() || (AgentAccess{Write: true}).CanRead() {
		t.Fatal("an exclusion or missing Read must withhold the journal")
	}
}
