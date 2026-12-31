package session

import (
	"path/filepath"
	"testing"
)

func TestFolderNamesTheStoreUnderTheStateDirectory(t *testing.T) {
	if got, want := Folder("/state"), filepath.Join("/state", "context-continuity"); got != want {
		t.Fatalf("Folder = %q, want %q", got, want)
	}
}
