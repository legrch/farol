package settings

import (
	"testing"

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
	other := rules.Host{ExecutablePath: "/y/codex", SelectedPath: "/y/codex", ExecutableSHA256: hex("d"), Version: "1.2.4",
		Protocol: "codex-app-server/v2", SchemaSHA256: hex("b"), BuildID: hex("c")}
	gone := other
	gone.MissingPath = "/x/codex"
	choose := func(host rules.Host) ChangeCommand {
		return ChangeCommand{Rule: rules.RecordHost(host, now), Saved: host.Replaces, Host: true}
	}
	s, w := open(t, saved)
	w.save = errPort
	failed := owned(t, s, choose(gone))
	if failed.Status == Done || s.floor == 0 || failed.Document.At("nativeHosts.codex.taskSource") != nil || !document.Same(w.file, saved) {
		t.Fatal("the failed save hides nothing", failed.Status, failed.Code, s.floor)
	}
	w.save, w.asked = nil, nil
	outcome(t, owned(t, s, choose(other)), Refused, "CODEX_HOST_INCOMPATIBLE")
	if !document.Same(w.file, saved) || w.order() != "" {
		t.Fatal("the file was written", w.order())
	}
	outcome(t, owned(t, s, choose(gone)), Done, "")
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
