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

func TestReadmitNeedsWholeJSONInTheManifest(t *testing.T) {
	if _, refusal := Readmit(Saved{Handle: "archive", Manifest: []byte("{")}); refusal != RetainedManifestInvalid {
		t.Fatalf("%q", refusal)
	}
	if _, refusal := Readmit(Saved{Handle: "archive"}); refusal != RetainedManifestInvalid {
		t.Fatalf("%q", refusal)
	}
}
