package audit

import (
	"path/filepath"
	"testing"
)

func TestFolderNamesTheLogUnderTheStateDirectory(t *testing.T) {
	if got, want := Folder("/state"), filepath.Join("/state", "operations"); got != want {
		t.Fatalf("Folder = %q, want %q", got, want)
	}
}
