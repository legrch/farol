package download

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestArchiveIsExact(t *testing.T) {
	digest := strings.Repeat("a", 64)
	want := Archive{Size: 3, SHA256: digest}
	if !want.Valid() || want.Mismatch(want) != nil {
		t.Fatal("an archive is not itself")
	}
	if got := want.Mismatch(Archive{Size: 2, SHA256: digest}); got == nil || got.Refusal != selection.ReleaseMismatch {
		t.Errorf("short = %v", got)
	}
	if got := want.Mismatch(Archive{Size: 3, SHA256: strings.Repeat("b", 64)}); got == nil || got.Refusal != selection.ChecksumMismatch {
		t.Errorf("altered = %v", got)
	}
	for _, bad := range []Archive{{0, digest}, {-1, digest}, {selection.MaxArchiveBytes + 1, digest}, {3, ""}, {3, strings.ToUpper(digest)}, {3, digest + "a"}} {
		if bad.Valid() {
			t.Errorf("%+v is valid", bad)
		}
	}
}
