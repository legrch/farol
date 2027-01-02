package delivery

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

const (
	first  = "00000000-0000-4000-8000-000000000001"
	second = "00000000-0000-4000-8000-000000000002"
)

func pending() Pending {
	return Pending{
		Backend:            "go-owner-v2",
		OperationID:        first,
		ProfileID:          first,
		WorkspaceID:        first,
		RelativePath:       "a.txt",
		ComputerGeneration: 3,
		BeforeSHA256:       strings.Repeat("a", 64),
		SubmittedAt:        "2026-10-04T00:00:00.123456789Z",
	}
}

func TestIdentityValidAndSame(t *testing.T) {
	whole := Identity{
		ProfileID:  first,
		OwnerID:    "owner",
		ComputerID: second,
		Generation: 7,
	}
	if !whole.Valid() {
		t.Fatal("refused")
	}
	for name, row := range map[string]struct {
		change func(*Identity)
		valid  bool
		same   bool
	}{
		"profile":       {func(i *Identity) { i.ProfileID = "profile" }, false, false},
		"other profile": {func(i *Identity) { i.ProfileID = second }, true, false},
		"no owner":      {func(i *Identity) { i.OwnerID = "" }, false, false},
		"long owner":    {func(i *Identity) { i.OwnerID = strings.Repeat("o", 81) }, false, false},
		"computer":      {func(i *Identity) { i.ComputerID = strings.ToUpper("a" + second[1:]) }, false, false},
		"no generation": {func(i *Identity) { i.Generation = 0 }, false, true},
		"unsafe":        {func(i *Identity) { i.Generation = 9007199254740992 }, false, true},
		"later":         {func(i *Identity) { i.Generation = 8 }, true, true},
	} {
		other := whole
		row.change(&other)
		if other.Valid() != row.valid || whole.Same(other) != row.same {
			t.Error(name, other.Valid(), whole.Same(other))
		}
	}
}

func TestPendingValid(t *testing.T) {
	if !pending().Valid() {
		t.Fatal("refused")
	}
	for name, change := range map[string]func(*Pending){
		"backend":    func(p *Pending) { p.Backend = "" },
		"operation":  func(p *Pending) { p.OperationID = "operation" },
		"profile":    func(p *Pending) { p.ProfileID = "profile" },
		"workspace":  func(p *Pending) { p.WorkspaceID = "workspace" },
		"generation": func(p *Pending) { p.ComputerGeneration = 0 },
		"unsafe":     func(p *Pending) { p.ComputerGeneration = 9007199254740992 },
		"path":       func(p *Pending) { p.RelativePath = "../a" },
		"hash":       func(p *Pending) { p.BeforeSHA256 = "a" },
		"time":       func(p *Pending) { p.SubmittedAt = "today" },
		"zone":       func(p *Pending) { p.SubmittedAt = "2026-10-04T00:00:00+00:00" },
		"epoch":      func(p *Pending) { p.SubmittedAt = "1970-01-01T00:00:00Z" },
	} {
		p := pending()
		change(&p)
		if p.Valid() {
			t.Error(name, "accepted")
		}
	}
}

func TestPendingAndSnapshotCopiesShareNothing(t *testing.T) {
	var none *Pending
	p := pending()
	if none.Clone() != nil || !none.Same(nil) || none.Same(&p) || p.Clone() == &p || !p.Clone().Same(&p) {
		t.Fatal("pending")
	}
	s := Snapshot{
		Revision: 1,
		Pending:  &p,
		Folders:  map[string]string{first: ""},
	}
	copied := s.Clone()
	copied.Pending.RelativePath = "b.txt"
	if p.RelativePath != "a.txt" {
		t.Fatal("the pending edit is shared")
	}
	for name, change := range map[string]func(*Snapshot){
		"revision":    func(s *Snapshot) { s.Revision++ },
		"current":     func(s *Snapshot) { s.Current.Generation++ },
		"invalidated": func(s *Snapshot) { s.VerificationInvalidated = true },
		"checked":     func(s *Snapshot) { s.Checked = first },
		"pending":     func(s *Snapshot) { s.Pending = nil },
	} {
		other := s.Clone()
		change(&other)
		if s.Same(other) {
			t.Error(name, "not told")
		}
	}
	other := s.Clone()
	other.Folders = nil
	if !s.Same(other) {
		t.Fatal("folders are compared")
	}
}

func TestSnapshotAfterAReplacement(t *testing.T) {
	p := pending()
	read := Snapshot{
		Revision: 4,
		Current:  Identity{Generation: 7},
		Checked:  first,
		Folders:  map[string]string{},
	}
	moved := func(by uint64) *Snapshot { return &Snapshot{Current: Identity{Generation: 7 + by}} }
	for name, row := range map[string]struct {
		invalidate bool
		readback   *Snapshot
		checked    string
		generation uint64
	}{
		"saved":               {false, moved(0), first, 7},
		"saved, moved":        {false, moved(1), first, 7},
		"invalidated":         {true, moved(0), "", 7},
		"invalidated, moved":  {true, moved(1), "", 8},
		"invalidated, two on": {true, moved(2), "", 7},
		"invalidated, unread": {true, nil, "", 7},
	} {
		got := read.After(&p, row.invalidate, row.readback)
		if got.Revision != 5 || got.Pending != &p || got.VerificationInvalidated != row.invalidate || got.Checked != row.checked ||
			got.Current.Generation != row.generation || got.Folders != nil {
			t.Error(name, got)
		}
	}
	read.VerificationInvalidated = true
	if !read.After(nil, false, nil).VerificationInvalidated {
		t.Fatal("an invalidation is withdrawn")
	}
}

func TestIdentityOfLeavesGenerationToTheStore(t *testing.T) {
	id := IdentityOf(authority.PublicationIdentity{
		ProfileID:  "p",
		OwnerID:    "o",
		ComputerID: "c",
	})
	if id != (Identity{
		OwnerID:    "o",
		ProfileID:  "p",
		ComputerID: "c",
	}) {
		t.Fatal(id)
	}
}
