package policy

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestExactASCIILimits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		valid func(string) bool
		good  []string
		bad   []string
	}{
		{"label", ValidName, []string{"a", "a0", "a-b_c.d", "constructor", "tostring", "hasownproperty", strings.Repeat("a", 80)}, []string{"", "A", "0a", "_a", "a_", "a..b", "a--b", "a._b", "é", strings.Repeat("a", 81)}},
		{"effort", ValidEffort, []string{"A_-9", strings.Repeat("A", 40)}, []string{"", "a.b", "é", strings.Repeat("a", 41)}},
		{"model", ValidModel, []string{"A_-.//9", strings.Repeat("A", 120)}, []string{"", "a b", "a:b", "é", strings.Repeat("a", 121)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range tc.good {
				if !tc.valid(value) {
					t.Errorf("rejected %q", value)
				}
			}
			for _, value := range tc.bad {
				if tc.valid(value) {
					t.Errorf("accepted %q", value)
				}
			}
		})
	}
	// Both exact count limits are allowed, independently of the raw JSON limit.
	p := Policy{}
	p.Harnesses = map[string]Harness{}
	for i := range 16 {
		h := Harness{
			DefaultModel: "m0",
			Models:       map[string]Model{},
		}
		for j := range 64 {
			h.Models[fmt.Sprintf("m%d", j)] = Model{Model: "fixture/m"}
		}
		p.Harnesses[fmt.Sprintf("h%d", i)] = h
	}
	p.DefaultHarness = "h0"
	if !p.Valid() {
		t.Fatal("exact counts rejected")
	}
}

func TestOnlyCodexIsAProvider(t *testing.T) {
	first := Supported()
	if !slices.Equal(first, []string{"codex"}) {
		t.Fatal(first)
	}
	first[0] = "crossed"
	if got := Supported(); got[0] != "codex" {
		t.Fatal("the list is shared", got)
	}
}
