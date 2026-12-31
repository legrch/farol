package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

func TestOnlyAnEnabledWithheldShellIsExplained(t *testing.T) {
	on := verified(t)
	off := on.With("computer.commands", "none")
	full := on.With("computer.commands", "full")
	for _, first := range []*document.Object{on, off} {
		s, _ := open(t, first)
		s.BindShell("executable_integrity")
		for _, doc := range []*document.Object{first, on, off, full, on} {
			s.adopt(doc)
			snapshot := s.Snapshot(t.Context())
			want := ""
			if doc == on {
				want = "executable_integrity"
			}
			if snapshot.Folders.ShellRefusal != want || snapshot.Folders.CommandsReady != access.Describe(doc).CommandsReady {
				t.Fatal(snapshot.Folders)
			}
		}
	}
	s, _ := open(t, on)
	s.BindShell("")
	if got := s.shown().Folders.ShellRefusal; got != "" {
		t.Fatal("available shell reported", got)
	}
	s.BindShell("/private/path")
	if got := s.shown().Folders.ShellRefusal; got != "unclassified" {
		t.Fatal("native text escaped", got)
	}
}
