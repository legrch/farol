package selection

import "testing"

func TestCatalogueAsksForItsOwnPagesOnly(t *testing.T) {
	const first = "https://api.github.com/repos/legrch/farol/releases?per_page=100"
	var list catalogue
	for index, want := range []string{first, first + "&page=2", first + "&page=3"} {
		if list.next() != want || list.complete() {
			t.Fatalf("page %d: %s", index+1, list.next())
		}
		if refusal := list.take(make([]any, pageSize)); refusal != "" {
			t.Fatal(refusal)
		}
	}
	// Without ids nothing shows that the pages stood still.
	if refusal := list.take([]any{}); refusal != ReleaseInvalid {
		t.Fatalf("%q", refusal)
	}
}
