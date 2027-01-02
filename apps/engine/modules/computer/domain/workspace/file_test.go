package workspace

import "testing"

func TestAPageIsCopiedWhole(t *testing.T) {
	next := uint64(6)
	page := &Page{
		Offset:     2,
		Size:       8,
		NextOffset: &next,
	}
	copied := page.Clone()
	next = 7
	if copied.Offset != 2 || copied.Size != 8 || *copied.NextOffset != 6 || (*Page)(nil).Clone() != nil || (&Page{Size: 1}).Clone().NextOffset != nil {
		t.Fatal(copied)
	}
}
