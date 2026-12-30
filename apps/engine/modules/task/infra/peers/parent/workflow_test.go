package parent

import "testing"

func TestWorkflowDefersTheRegistryLookup(t *testing.T) {
	called := false
	entries := Workflow(func() Registry { called = true; return nil })
	if called || entries == nil {
		t.Fatal("looked up the registry at construction")
	}
}
