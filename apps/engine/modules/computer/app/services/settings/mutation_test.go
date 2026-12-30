package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// A host change that was not saved hides in memory what the file still proves.
// The proven Codex is judged as the file has it.
func TestAProvenCodexStaysWhereAFailedSaveHidIt(t *testing.T) {
	const now = "2026-10-04T10:00:00.000Z"
	saved, err := rules.RecordHost(provenCodex(t), now)(verified(t))
	if err != nil {
		t.Fatal(err)
	}
	s, w, p, at := choosing(t, saved)
	p.answer = lacking("/y/codex", otherDigest)
	p.answer.Version = "1.2.4"
	at.gone = []string{"/x/codex"}
	choose := func() connector.Recorded {
		t.Helper()
		got, err := pick(t, s, "/y/codex").Apply(ByOwner(t.Context()))
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	w.save = errPort
	failed := choose()
	if failed.Status == connector.RecordDone || s.floor == 0 || failed.Document.At("nativeHosts.codex.taskSource") != nil || !document.Same(w.file, saved) {
		t.Fatal("the failed save hides nothing", failed.Status, failed.Code, s.floor)
	}
	w.save, w.asked = nil, nil
	at.gone = nil
	if got := choose(); got.Status != connector.RecordRefused || got.Code != "CODEX_HOST_INCOMPATIBLE" {
		t.Fatal(got)
	}
	if !document.Same(w.file, saved) || w.order() != "" {
		t.Fatal("the file was written", w.order())
	}
	at.gone = []string{"/x/codex"}
	if got := choose(); got.Status != connector.RecordDone || got.Code != "" {
		t.Fatal(got)
	}
	if w.file.Text("nativeHosts.codex.executablePath") != "/y/codex" {
		t.Fatal("a Codex that is gone was kept")
	}
}

func hex(c string) string {
	out := ""
	for range 64 {
		out += c
	}
	return out
}
