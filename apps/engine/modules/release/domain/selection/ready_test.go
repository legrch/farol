package selection

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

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
	if _, refusal := Readmit(Saved{Handle: "archive", Manifest: []byte("{")}, signature.Pin{}); refusal != RetainedManifestInvalid {
		t.Fatalf("%q", refusal)
	}
	if _, refusal := Readmit(Saved{Handle: "archive"}, signature.Pin{}); refusal != RetainedManifestInvalid {
		t.Fatalf("%q", refusal)
	}
}
