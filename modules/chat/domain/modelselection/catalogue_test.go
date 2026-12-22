package modelselection

import (
	"strings"
	"sync"
	"testing"
)

func TestSnapshotCloneAndIndependentResolution(t *testing.T) {
	s := fixture()
	copy := CloneSnapshot(s)
	copy.Entries[0].Efforts[0] = "mutated"
	if s.Entries[0].Efforts[0] != "balanced" {
		t.Fatal("clone shared effort storage")
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Go(func() {
			r, err := Resolve(s, s.Scope, 150, Request{Slug: "text", Effort: "careful"})
			if err != nil {
				t.Error(err)
			}
			if r.Pin().AccountID != "account-a" {
				t.Error("scope leaked")
			}
		})
	}
	wg.Wait()
}

func TestSnapshotBoundsAndRouteSources(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Snapshot)
	}{
		{"invalid UTF8", func(s *Snapshot) { s.Entries[0].Slug = string([]byte{0xff}) }},
		{"slug length", func(s *Snapshot) { s.Entries[0].Slug = strings.Repeat("a", 257) }},
		{"control character", func(s *Snapshot) { s.Entries[0].DisplayName = "Text\x00" }},
		{"account length", func(s *Snapshot) { s.Scope.AccountID = strings.Repeat("a", 257) }},
		{"epoch zero", func(s *Snapshot) { s.Epoch = 0 }},
		{"invalid expiry", func(s *Snapshot) { s.ExpiresAtMillis = s.ObservedAtMillis }},
		{"entry bound", func(s *Snapshot) { s.Entries = make([]Entry, 2049) }},
		{"effort bound", func(s *Snapshot) { s.Entries[0].Efforts = make([]string, 33) }},
	} {
		t.Run(tc.name, func(t *testing.T) { s := fixture(); tc.change(&s); requireCode(t, ValidateSnapshot(s), Invalid) })
	}
	for _, tc := range []struct {
		route  Route
		source Source
	}{
		{Route{"openai", PlanInference, Plan}, SIWC},
		{Route{"codex", CodexTask, Plan}, AppServer},
		{Route{"codex", CodexTask, API}, AppServer},
		{Route{"farol", BrowserChat, Plan}, Browser},
	} {
		s := fixture()
		s.Scope.Route = tc.route
		s.Source = tc.source
		if err := ValidateSnapshot(s); err != nil {
			t.Fatalf("supported route rejected %+v: %v", tc, err)
		}
	}
}
