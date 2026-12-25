package selection

import "testing"

func TestABuildWithoutANumberSupersedesNothing(t *testing.T) {
	kept := Kept{Handle: "archive", Manifest: Manifest{Repository: repository, Channel: Stable, Version: "0.5.9", BuildVersion: "9"}}
	running := Running{Installed: Installed{Version: "0.6.0", BuildVersion: "10"}, Channel: Stable}
	if !kept.Superseded(running, false) || kept.Offered(running) != RetainedVersionMismatch {
		t.Fatal("a later build does not supersede the package")
	}
	running.BuildVersion = ""
	if kept.Superseded(running, false) || kept.Offered(running) != RetainedVersionMismatch {
		t.Fatal("a build without a number decided about the package")
	}
}

func TestKeptKeepsWhatTheRecordSays(t *testing.T) {
	for _, row := range loadCases(t).Records {
		if row.Name != "v0.5.34: its own ready record" {
			continue
		}
		kept, refusal := ReadKept(row.bytes(t))
		if refusal != "" || kept.Engaged || kept.Notes != "Fixes." || kept.Handle == "" || kept.Manifest.Version != "0.5.34" {
			t.Fatalf("%+v %q", kept, refusal)
		}
		return
	}
	t.Fatal("no such row")
}
